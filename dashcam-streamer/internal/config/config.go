package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	VideoDir   string        `yaml:"video_dir"`
	DBPath     string        `yaml:"db_path"`
	FFmpegPath string        `yaml:"ffmpeg_path"`
	HTTPAddr   string        `yaml:"http_addr"`
	ScanInterval time.Duration `yaml:"scan_interval"`
	ClipDuration time.Duration `yaml:"clip_duration"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	cfg.SetDefaults()
	return &cfg, nil
}

func (c *Config) SetDefaults() {
	if c.FFmpegPath == "" {
		c.FFmpegPath = "ffmpeg"
	}
	if c.HTTPAddr == "" {
		c.HTTPAddr = ":8080"
	}
	if c.ScanInterval == 0 {
		c.ScanInterval = 30 * time.Second
	}
	if c.ClipDuration == 0 {
		c.ClipDuration = 60 * time.Second
	}
}
