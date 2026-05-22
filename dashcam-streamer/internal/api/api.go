package api

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"dashcam-streamer/internal/config"
	"dashcam-streamer/internal/database"
	"dashcam-streamer/internal/streamer"
)

type API struct {
	cfg         *config.Config
	db          *database.Database
	streamer    *streamer.Streamer
	router      *gin.Engine
	hlsSessions map[string]*streamer.HLSSession
	hlsMutex    sync.RWMutex
}

type ClipResponse struct {
	ID        int64  `json:"id"`
	FilePath  string `json:"file_path"`
	Filename  string `json:"filename"`
	StartTime int64  `json:"start_time"`
	EndTime   int64  `json:"end_time"`
	Duration  int64  `json:"duration"`
	FileSize  int64  `json:"file_size"`
}

func New(cfg *config.Config, db *database.Database, st *streamer.Streamer) *API {
	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()

	api := &API{
		cfg:         cfg,
		db:          db,
		streamer:    st,
		router:      r,
		hlsSessions: make(map[string]*streamer.HLSSession),
	}

	r.Use(CORS())

	r.GET("/api/health", api.Health)
	r.GET("/api/clips", api.ListClips)
	r.GET("/api/clips/latest", api.LatestClip)
	r.GET("/api/stream", api.StreamVideo)
	r.GET("/api/hls/start", api.StartHLSSession)
	r.GET("/api/hls/:session/playlist.m3u8", api.ServeHLSPlaylist)
	r.GET("/api/hls/:session/:segment", api.ServeHLSSegment)
	r.GET("/api/clip/:id", api.ServeClip)

	go api.cleanupHLSSessions()

	return api
}

func (a *API) Handler() http.Handler {
	return a.router
}

func CORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Range")
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}
		c.Next()
	}
}

func (a *API) Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "ok",
		"time":   time.Now().Unix(),
	})
}

func (a *API) ListClips(c *gin.Context) {
	startStr := c.Query("start")
	endStr := c.Query("end")

	var start, end time.Time
	var err error

	if startStr != "" {
		start, err = parseTime(startStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid start time"})
			return
		}
	} else {
		start = time.Now().Add(-24 * time.Hour)
	}

	if endStr != "" {
		end, err = parseTime(endStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid end time"})
			return
		}
	} else {
		end = time.Now()
	}

	clips, err := a.db.FindByTimeRange(start, end)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	resp := make([]*ClipResponse, 0, len(clips))
	for _, clip := range clips {
		resp = append(resp, toClipResponse(clip))
	}

	c.JSON(http.StatusOK, gin.H{
		"count": len(resp),
		"clips": resp,
	})
}

func (a *API) LatestClip(c *gin.Context) {
	clips, err := a.db.FindByTimeRange(time.Now().Add(-24*time.Hour), time.Now())
	if err != nil || len(clips) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "no clips found"})
		return
	}

	latest := clips[len(clips)-1]
	c.JSON(http.StatusOK, toClipResponse(latest))
}

func (a *API) StreamVideo(c *gin.Context) {
	startStr := c.Query("start")
	endStr := c.Query("end")

	if startStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "start time required"})
		return
	}

	start, err := parseTime(startStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid start time"})
		return
	}

	var end time.Time
	if endStr != "" {
		end, err = parseTime(endStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid end time"})
			return
		}
	} else {
		end = start.Add(5 * time.Minute)
	}

	result, err := a.streamer.BuildStream(start, end)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	defer result.Close()

	filename := fmt.Sprintf("dashcam_%s_%s.mp4",
		start.Format("20060102_150405"),
		end.Format("150405"))

	c.Header("Content-Type", "video/mp4")
	c.Header("Content-Disposition", fmt.Sprintf("inline; filename=\"%s\"", filename))
	c.Header("Accept-Ranges", "none")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	buf := make([]byte, 128*1024)

	c.Stream(func(w io.Writer) bool {
		n, err := result.Reader.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return false
			}
		}
		if err != nil {
			return false
		}
		return true
	})

	c.Writer.Flush()
}

func (a *API) StartHLSSession(c *gin.Context) {
	startStr := c.Query("start")
	endStr := c.Query("end")

	if startStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "start time required"})
		return
	}

	start, err := parseTime(startStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid start time"})
		return
	}

	var end time.Time
	if endStr != "" {
		end, err = parseTime(endStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid end time"})
			return
		}
	} else {
		end = start.Add(5 * time.Minute)
	}

	baseURL := fmt.Sprintf("http://%s", c.Request.Host)
	session, err := a.streamer.BuildHLSSession(start, end, baseURL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	a.hlsMutex.Lock()
	a.hlsSessions[session.ID] = session
	a.hlsMutex.Unlock()

	playlistURL := fmt.Sprintf("/api/hls/%s/playlist.m3u8", session.ID)

	c.JSON(http.StatusOK, gin.H{
		"session_id":   session.ID,
		"playlist_url": playlistURL,
		"start_time":   session.StartTime.Unix(),
		"end_time":     session.EndTime.Unix(),
	})
}

func (a *API) ServeHLSPlaylist(c *gin.Context) {
	sessionID := c.Param("session")

	a.hlsMutex.RLock()
	session, exists := a.hlsSessions[sessionID]
	a.hlsMutex.RUnlock()

	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "session not found"})
		return
	}

	playlistPath := filepath.Join(session.SegmentDir, "playlist.m3u8")

	timeout := time.After(10 * time.Second)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	var data []byte
	var readErr error

WaitLoop:
	for {
		select {
		case <-timeout:
			c.JSON(http.StatusNotFound, gin.H{"error": "playlist not generated"})
			return
		case <-ticker.C:
			if _, err := os.Stat(playlistPath); err == nil {
				data, readErr = os.ReadFile(playlistPath)
				if readErr == nil {
					break WaitLoop
				}
			}
		}
	}

	c.Header("Content-Type", "application/vnd.apple.mpegurl")
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "application/vnd.apple.mpegurl", data)
}

func (a *API) ServeHLSSegment(c *gin.Context) {
	sessionID := c.Param("session")
	segment := c.Param("segment")

	a.hlsMutex.RLock()
	session, exists := a.hlsSessions[sessionID]
	a.hlsMutex.RUnlock()

	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "session not found"})
		return
	}

	segmentPath := filepath.Join(session.SegmentDir, segment)
	if _, err := os.Stat(segmentPath); os.IsNotExist(err) {
		c.JSON(http.StatusNotFound, gin.H{"error": "segment not found"})
		return
	}

	c.Header("Content-Type", "video/MP2T")
	c.Header("Cache-Control", "public, max-age=3600")
	c.File(segmentPath)
}

func (a *API) cleanupHLSSessions() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		a.hlsMutex.Lock()
		for id, session := range a.hlsSessions {
			if time.Since(session.CreatedAt) > 30*time.Minute {
				session.Cleanup()
				delete(a.hlsSessions, id)
			}
		}
		a.hlsMutex.Unlock()
	}
}

func (a *API) ServeClip(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid clip id"})
		return
	}

	clips, err := a.db.GetAll()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var clip *database.VideoClip
	for _, c := range clips {
		if c.ID == id {
			clip = c
			break
		}
	}

	if clip == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "clip not found"})
		return
	}

	http.ServeFile(c.Writer, c.Request, clip.FilePath)
}

func parseTime(s string) (time.Time, error) {
	if ts, err := strconv.ParseInt(s, 10, 64); err == nil {
		if ts > 1e12 {
			return time.UnixMilli(ts), nil
		}
		return time.Unix(ts, 0), nil
	}

	layouts := []string{
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"20060102_150405",
		"2006-01-02",
	}

	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("unrecognized time format: %s", s)
}

func toClipResponse(clip *database.VideoClip) *ClipResponse {
	return &ClipResponse{
		ID:        clip.ID,
		FilePath:  clip.FilePath,
		Filename:  clip.Filename,
		StartTime: clip.StartTime.Unix(),
		EndTime:   clip.EndTime.Unix(),
		Duration:  int64(clip.Duration.Seconds()),
		FileSize:  clip.FileSize,
	}
}
