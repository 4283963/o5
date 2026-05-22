package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"dashcam-streamer/internal/api"
	"dashcam-streamer/internal/config"
	"dashcam-streamer/internal/database"
	"dashcam-streamer/internal/scanner"
	"dashcam-streamer/internal/streamer"
)

var (
	configPath = flag.String("config", "config.yaml", "path to config file")
	videoDir   = flag.String("video-dir", "", "directory containing video clips (overrides config)")
	dbPath     = flag.String("db", "", "path to database file (overrides config)")
	httpAddr   = flag.String("addr", "", "HTTP listen address (overrides config)")
)

func main() {
	flag.Parse()

	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	overrideConfig(cfg)

	log.Printf("starting dashcam streamer")
	log.Printf("  video dir: %s", cfg.VideoDir)
	log.Printf("  database: %s", cfg.DBPath)
	log.Printf("  http addr: %s", cfg.HTTPAddr)

	if err := os.MkdirAll(cfg.VideoDir, 0755); err != nil {
		log.Fatalf("create video dir: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0755); err != nil && filepath.Dir(cfg.DBPath) != "." {
		log.Fatalf("create db dir: %v", err)
	}

	db, err := database.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()

	st := streamer.New(cfg, db)

	sc, err := scanner.New(cfg, db)
	if err != nil {
		log.Fatalf("create scanner: %v", err)
	}
	defer sc.Close()

	a := api.New(cfg, db, st)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		if err := sc.Run(ctx); err != nil && err != context.Canceled {
			log.Printf("scanner error: %v", err)
		}
	}()

	srv := &http.Server{
		Addr:    cfg.HTTPAddr,
		Handler: a.Handler(),
	}

	go func() {
		log.Printf("HTTP server listening on %s", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("shutting down...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown error: %v", err)
	}

	log.Println("stopped")
}

func loadConfig() (*config.Config, error) {
	if _, err := os.Stat(*configPath); os.IsNotExist(err) {
		log.Printf("config file not found, using defaults")
		cfg := &config.Config{
			VideoDir: "./videos",
			DBPath:   "./data/dashcam.db",
		}
		cfg.SetDefaults()
		return cfg, nil
	}
	return config.Load(*configPath)
}

func overrideConfig(cfg *config.Config) {
	if *videoDir != "" {
		cfg.VideoDir = *videoDir
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}
	if *httpAddr != "" {
		cfg.HTTPAddr = *httpAddr
	}

	cfg.VideoDir, _ = filepath.Abs(cfg.VideoDir)
	cfg.DBPath, _ = filepath.Abs(cfg.DBPath)
}
