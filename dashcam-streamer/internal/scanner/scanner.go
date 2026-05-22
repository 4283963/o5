package scanner

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"dashcam-streamer/internal/config"
	"dashcam-streamer/internal/database"
	"dashcam-streamer/pkg/filename"
)

type Scanner struct {
	cfg     *config.Config
	db      *database.Database
	watcher *fsnotify.Watcher
	mu      sync.Mutex
}

func New(cfg *config.Config, db *database.Database) (*Scanner, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	return &Scanner{
		cfg:     cfg,
		db:      db,
		watcher: watcher,
	}, nil
}

func (s *Scanner) Run(ctx context.Context) error {
	if err := s.FullScan(); err != nil {
		log.Printf("initial full scan error: %v", err)
	}

	if err := s.watcher.Add(s.cfg.VideoDir); err != nil {
		log.Printf("watcher add error: %v", err)
	}

	go s.watchLoop(ctx)

	scanTicker := time.NewTicker(s.cfg.ScanInterval)
	defer scanTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-scanTicker.C:
			if err := s.FullScan(); err != nil {
				log.Printf("periodic scan error: %v", err)
			}
		}
	}
}

func (s *Scanner) Close() error {
	return s.watcher.Close()
}

func (s *Scanner) FullScan() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	log.Printf("starting full scan of %s", s.cfg.VideoDir)

	files, err := os.ReadDir(s.cfg.VideoDir)
	if err != nil {
		return err
	}

	knownFiles := make(map[string]bool)
	allClips, err := s.db.GetAll()
	if err == nil {
		for _, clip := range allClips {
			knownFiles[clip.FilePath] = true
		}
	}

	added := 0
	removed := 0

	for _, f := range files {
		if f.IsDir() || !filename.IsVideoFile(f.Name()) {
			continue
		}

		fullPath := filepath.Join(s.cfg.VideoDir, f.Name())
		knownFiles[fullPath] = false

		if err := s.processFile(fullPath); err != nil {
			log.Printf("process %s: %v", f.Name(), err)
			continue
		}
		added++
	}

	for path, stillExists := range knownFiles {
		if stillExists {
			if err := s.db.DeleteClip(path); err != nil {
				log.Printf("delete %s: %v", path, err)
				continue
			}
			removed++
		}
	}

	log.Printf("scan complete: added %d, removed %d", added, removed)
	return nil
}

func (s *Scanner) watchLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-s.watcher.Events:
			if !ok {
				return
			}
			s.handleEvent(event)
		case err, ok := <-s.watcher.Errors:
			if !ok {
				return
			}
			log.Printf("watcher error: %v", err)
		}
	}
}

func (s *Scanner) handleEvent(event fsnotify.Event) {
	if !filename.IsVideoFile(event.Name) {
		return
	}

	switch {
	case event.Op&(fsnotify.Create|fsnotify.Write) != 0:
		if err := s.processFile(event.Name); err != nil {
			log.Printf("process %s: %v", event.Name, err)
		}
	case event.Op&fsnotify.Remove != 0:
		if err := s.db.DeleteClip(event.Name); err != nil {
			log.Printf("delete %s: %v", event.Name, err)
		}
	case event.Op&fsnotify.Rename != 0:
		if err := s.db.DeleteClip(event.Name); err != nil {
			log.Printf("delete (rename) %s: %v", event.Name, err)
		}
	}
}

func (s *Scanner) processFile(filePath string) error {
	parsed, err := filename.Parse(filePath)
	if err != nil {
		return err
	}

	info, err := os.Stat(filePath)
	if err != nil {
		return err
	}

	if info.Size() == 0 {
		return nil
	}

	clip := &database.VideoClip{
		FilePath:  filePath,
		Filename:  parsed.Filename,
		StartTime: parsed.Timestamp,
		EndTime:   parsed.Timestamp.Add(parsed.Duration),
		Duration:  parsed.Duration,
		FileSize:  info.Size(),
	}

	return s.db.UpsertClip(clip)
}
