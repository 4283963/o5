package streamer

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"dashcam-streamer/internal/config"
	"dashcam-streamer/internal/database"
)

type Streamer struct {
	cfg *config.Config
	db  *database.Database
}

type StreamRequest struct {
	StartTime time.Time
	EndTime   time.Time
}

type StreamResult struct {
	Clips      []*database.VideoClip
	Reader     io.ReadCloser
	Cmd        *exec.Cmd
	TotalBytes int64
	cleanup    func()
}

func New(cfg *config.Config, db *database.Database) *Streamer {
	return &Streamer{cfg: cfg, db: db}
}

func (s *Streamer) QueryClips(start, end time.Time) ([]*database.VideoClip, error) {
	clips, err := s.db.FindByTimeRange(start, end)
	if err != nil {
		return nil, err
	}
	if len(clips) == 0 {
		return nil, fmt.Errorf("no clips found for time range %s to %s", start, end)
	}
	return clips, nil
}

func (s *Streamer) BuildStream(start, end time.Time) (*StreamResult, error) {
	clips, err := s.QueryClips(start, end)
	if err != nil {
		return nil, err
	}

	for _, clip := range clips {
		if _, err := os.Stat(clip.FilePath); os.IsNotExist(err) {
			return nil, fmt.Errorf("clip file not found: %s", clip.FilePath)
		}
	}

	startOffset := start.Sub(clips[0].StartTime).Seconds()
	if startOffset < 0 {
		startOffset = 0
	}

	totalDuration := end.Sub(start).Seconds()
	if totalDuration <= 0 {
		totalDuration = clips[len(clips)-1].EndTime.Sub(start).Seconds()
	}

	cmd, cleanup, err := s.buildFFmpegCommand(clips, startOffset, totalDuration)
	if err != nil {
		return nil, err
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		return nil, fmt.Errorf("create stdout pipe: %w", err)
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		stdout.Close()
		return nil, fmt.Errorf("create stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		if cleanup != nil {
			cleanup()
		}
		stdout.Close()
		stderr.Close()
		return nil, fmt.Errorf("start ffmpeg: %w", err)
	}

	go func() {
		errBuf, _ := io.ReadAll(stderr)
		if len(errBuf) > 0 {
			fmt.Fprintf(os.Stderr, "[ffmpeg] %s\n", errBuf)
		}
	}()

	var totalBytes int64
	for _, clip := range clips {
		totalBytes += clip.FileSize
	}

	return &StreamResult{
		Clips:      clips,
		Reader:     stdout,
		Cmd:        cmd,
		TotalBytes: totalBytes,
		cleanup:    cleanup,
	}, nil
}

func (s *Streamer) buildFFmpegCommand(clips []*database.VideoClip, startOffset, duration float64) (*exec.Cmd, func(), error) {
	if len(clips) == 1 {
		return s.buildSingleClipCmd(clips[0], startOffset, duration)
	}
	return s.buildMultiClipConcatCmd(clips, startOffset, duration)
}

func (s *Streamer) buildSingleClipCmd(clip *database.VideoClip, startOffset, duration float64) (*exec.Cmd, func(), error) {
	args := []string{
		"-ss", fmt.Sprintf("%.3f", startOffset),
		"-i", clip.FilePath,
		"-t", fmt.Sprintf("%.3f", duration),
		"-vf", "setpts=PTS-STARTPTS",
		"-af", "aresample=async=1:min_hard_comp=0.100000:first_pts=0",
		"-c:v", "libx264",
		"-preset", "ultrafast",
		"-tune", "zerolatency",
		"-c:a", "aac",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof+omit_tfhd_offset",
		"-f", "mp4",
		"-y",
		"pipe:1",
	}
	return exec.Command(s.cfg.FFmpegPath, args...), nil, nil
}

func (s *Streamer) buildMultiClipConcatCmd(clips []*database.VideoClip, startOffset, duration float64) (*exec.Cmd, func(), error) {
	filterComplex := ""
	inputs := []string{}

	for i, clip := range clips {
		inputs = append(inputs, "-i", clip.FilePath)
		filterComplex += fmt.Sprintf("[%d:v]setpts=PTS-STARTPTS,fps=30[v%d];", i, i)
		filterComplex += fmt.Sprintf("[%d:a]aresample=async=1:min_hard_comp=0.100000:first_pts=0[a%d];", i, i)
	}

	for i := range clips {
		filterComplex += fmt.Sprintf("[v%d][a%d]", i, i)
	}

	filterComplex += fmt.Sprintf("concat=n=%d:v=1:a=1[outv][outa]", len(clips))

	args := []string{
		"-hide_banner",
		"-loglevel", "error",
	}
	args = append(args, inputs...)
	args = append(args,
		"-ss", fmt.Sprintf("%.3f", startOffset),
		"-t", fmt.Sprintf("%.3f", duration),
		"-filter_complex", filterComplex,
		"-map", "[outv]",
		"-map", "[outa]",
		"-c:v", "libx264",
		"-preset", "ultrafast",
		"-tune", "zerolatency",
		"-g", "30",
		"-keyint_min", "30",
		"-sc_threshold", "0",
		"-c:a", "aac",
		"-b:a", "128k",
		"-ar", "44100",
		"-ac", "2",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof+omit_tfhd_offset",
		"-f", "mp4",
		"-y",
		"pipe:1",
	)

	return exec.Command(s.cfg.FFmpegPath, args...), nil, nil
}

func (r *StreamResult) Close() error {
	if r.Reader != nil {
		r.Reader.Close()
	}
	if r.Cmd != nil {
		if r.Cmd.Process != nil {
			r.Cmd.Process.Kill()
		}
		go func() {
			r.Cmd.Wait()
			if r.cleanup != nil {
				r.cleanup()
			}
		}()
	}
	return nil
}

type HLSSession struct {
	ID        string
	StartTime time.Time
	EndTime   time.Time
	Clips     []*database.VideoClip
	SegmentDir string
	Cmd       *exec.Cmd
	CreatedAt time.Time
}

func (s *Streamer) BuildHLSSession(start, end time.Time, baseURL string) (*HLSSession, error) {
	clips, err := s.QueryClips(start, end)
	if err != nil {
		return nil, err
	}

	for _, clip := range clips {
		if _, err := os.Stat(clip.FilePath); os.IsNotExist(err) {
			return nil, fmt.Errorf("clip file not found: %s", clip.FilePath)
		}
	}

	sessionID := fmt.Sprintf("hls_%d", time.Now().UnixNano())
	segmentDir, err := os.MkdirTemp("", sessionID)
	if err != nil {
		return nil, fmt.Errorf("create segment dir: %w", err)
	}

	startOffset := start.Sub(clips[0].StartTime).Seconds()
	if startOffset < 0 {
		startOffset = 0
	}

	totalDuration := end.Sub(start).Seconds()
	if totalDuration <= 0 {
		totalDuration = clips[len(clips)-1].EndTime.Sub(start).Seconds()
	}

	cmd, err := s.buildHLSCommand(clips, startOffset, totalDuration, segmentDir)
	if err != nil {
		os.RemoveAll(segmentDir)
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		os.RemoveAll(segmentDir)
		return nil, fmt.Errorf("start ffmpeg hls: %w", err)
	}

	go func() {
		cmd.Wait()
	}()

	return &HLSSession{
		ID:         sessionID,
		StartTime:  start,
		EndTime:    end,
		Clips:      clips,
		SegmentDir: segmentDir,
		Cmd:        cmd,
		CreatedAt:  time.Now(),
	}, nil
}

func (s *Streamer) buildHLSCommand(clips []*database.VideoClip, startOffset, duration float64, outDir string) (*exec.Cmd, error) {
	filterComplex := ""
	inputs := []string{}

	for i, clip := range clips {
		inputs = append(inputs, "-i", clip.FilePath)
		filterComplex += fmt.Sprintf("[%d:v]setpts=PTS-STARTPTS[v%d];", i, i)
		filterComplex += fmt.Sprintf("[%d:a]aresample=async=1:min_hard_comp=0.100000:first_pts=0[a%d];", i, i)
	}

	for i := range clips {
		filterComplex += fmt.Sprintf("[v%d][a%d]", i, i)
	}

	filterComplex += fmt.Sprintf("concat=n=%d:v=1:a=1[outv][outa]", len(clips))

	args := []string{
		"-hide_banner",
		"-loglevel", "error",
	}
	args = append(args, inputs...)
	args = append(args,
		"-ss", fmt.Sprintf("%.3f", startOffset),
		"-t", fmt.Sprintf("%.3f", duration),
		"-filter_complex", filterComplex,
		"-map", "[outv]",
		"-map", "[outa]",
		"-c:v", "libx264",
		"-preset", "ultrafast",
		"-tune", "zerolatency",
		"-g", "30",
		"-keyint_min", "30",
		"-sc_threshold", "0",
		"-b:v", "1M",
		"-maxrate", "1.5M",
		"-bufsize", "2M",
		"-c:a", "aac",
		"-b:a", "128k",
		"-ar", "44100",
		"-ac", "2",
		"-f", "hls",
		"-hls_time", "2",
		"-hls_list_size", "0",
		"-hls_flags", "independent_segments+append_list",
		"-hls_segment_type", "mpegts",
		filepath.Join(outDir, "playlist.m3u8"),
	)

	return exec.Command(s.cfg.FFmpegPath, args...), nil
}

func (h *HLSSession) Cleanup() {
	if h.Cmd != nil && h.Cmd.Process != nil {
		h.Cmd.Process.Kill()
	}
	os.RemoveAll(h.SegmentDir)
}
