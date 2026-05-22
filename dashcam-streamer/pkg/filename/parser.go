package filename

import (
	"fmt"
	"path/filepath"
	"regexp"
	"time"
)

type ParsedFilename struct {
	Timestamp time.Time
	Duration  time.Duration
	Filename  string
	FilePath  string
}

var patterns = []struct {
	re       *regexp.Regexp
	layout   string
	duration time.Duration
}{
	{
		re:       regexp.MustCompile(`^(\d{8})_(\d{6})\.mp4$`),
		layout:   "20060102_150405",
		duration: 60 * time.Second,
	},
	{
		re:       regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})_(\d{2})-(\d{2})-(\d{2})\.mp4$`),
		layout:   "2006-01-02_15-04-05",
		duration: 60 * time.Second,
	},
	{
		re:       regexp.MustCompile(`^(\d{14})\.mp4$`),
		layout:   "20060102150405",
		duration: 60 * time.Second,
	},
	{
		re:       regexp.MustCompile(`^(\d{8})_(\d{6})_(\d+)\.mp4$`),
		layout:   "20060102_150405",
		duration: 60 * time.Second,
	},
}

func Parse(filePath string) (*ParsedFilename, error) {
	filename := filepath.Base(filePath)

	for _, p := range patterns {
		matches := p.re.FindStringSubmatch(filename)
		if matches == nil {
			continue
		}

		var tsStr string
		if len(matches) == 3 {
			tsStr = matches[1] + "_" + matches[2]
		} else if len(matches) == 7 {
			tsStr = fmt.Sprintf("%s-%s-%s_%s-%s-%s", matches[1], matches[2], matches[3], matches[4], matches[5], matches[6])
		} else if len(matches) == 2 {
			tsStr = matches[1]
		} else if len(matches) == 4 {
			tsStr = matches[1] + "_" + matches[2]
		}

		t, err := time.ParseInLocation(p.layout, tsStr, time.Local)
		if err != nil {
			continue
		}

		return &ParsedFilename{
			Timestamp: t,
			Duration:  p.duration,
			Filename:  filename,
			FilePath:  filePath,
		}, nil
	}

	return nil, fmt.Errorf("unrecognized filename format: %s", filename)
}

func Format(t time.Time) string {
	return t.Format("20060102_150405") + ".mp4"
}

func IsVideoFile(filename string) bool {
	ext := filepath.Ext(filename)
	return ext == ".mp4" || ext == ".MP4"
}
