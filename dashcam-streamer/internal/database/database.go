package database

import (
	"database/sql"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type VideoClip struct {
	ID        int64
	FilePath  string
	Filename  string
	StartTime time.Time
	EndTime   time.Time
	Duration  time.Duration
	FileSize  int64
	CreatedAt time.Time
}

type Database struct {
	db *sql.DB
}

func Open(path string) (*Database, error) {
	db, err := sql.Open("sqlite3", path+"?_journal=WAL&_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping db: %w", err)
	}

	d := &Database{db: db}
	if err := d.initSchema(); err != nil {
		return nil, err
	}

	return d, nil
}

func (d *Database) initSchema() error {
	schema := `
	CREATE TABLE IF NOT EXISTS video_clips (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		file_path TEXT NOT NULL UNIQUE,
		filename TEXT NOT NULL,
		start_time DATETIME NOT NULL,
		end_time DATETIME NOT NULL,
		duration_seconds INTEGER NOT NULL,
		file_size INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE INDEX IF NOT EXISTS idx_start_time ON video_clips(start_time);
	CREATE INDEX IF NOT EXISTS idx_end_time ON video_clips(end_time);
	CREATE INDEX IF NOT EXISTS idx_time_range ON video_clips(start_time, end_time);
	`
	_, err := d.db.Exec(schema)
	return err
}

func (d *Database) Close() error {
	return d.db.Close()
}

func (d *Database) UpsertClip(clip *VideoClip) error {
	query := `
	INSERT INTO video_clips (file_path, filename, start_time, end_time, duration_seconds, file_size)
	VALUES (?, ?, ?, ?, ?, ?)
	ON CONFLICT(file_path) DO UPDATE SET
		filename = excluded.filename,
		start_time = excluded.start_time,
		end_time = excluded.end_time,
		duration_seconds = excluded.duration_seconds,
		file_size = excluded.file_size
	`
	_, err := d.db.Exec(query,
		clip.FilePath,
		clip.Filename,
		clip.StartTime,
		clip.EndTime,
		int64(clip.Duration.Seconds()),
		clip.FileSize,
	)
	return err
}

func (d *Database) DeleteClip(filePath string) error {
	_, err := d.db.Exec("DELETE FROM video_clips WHERE file_path = ?", filePath)
	return err
}

func (d *Database) FindByTimeRange(start, end time.Time) ([]*VideoClip, error) {
	query := `
	SELECT id, file_path, filename, start_time, end_time, duration_seconds, file_size, created_at
	FROM video_clips
	WHERE end_time >= ? AND start_time <= ?
	ORDER BY start_time ASC
	`
	rows, err := d.db.Query(query, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var clips []*VideoClip
	for rows.Next() {
		clip := &VideoClip{}
		var durSec int64
		var createdAtStr string
		err := rows.Scan(
			&clip.ID,
			&clip.FilePath,
			&clip.Filename,
			&clip.StartTime,
			&clip.EndTime,
			&durSec,
			&clip.FileSize,
			&createdAtStr,
		)
		if err != nil {
			return nil, err
		}
		clip.Duration = time.Duration(durSec) * time.Second
		clip.CreatedAt, _ = time.Parse("2006-01-02 15:04:05", createdAtStr)
		clips = append(clips, clip)
	}
	return clips, rows.Err()
}

func (d *Database) GetAll() ([]*VideoClip, error) {
	query := `
	SELECT id, file_path, filename, start_time, end_time, duration_seconds, file_size, created_at
	FROM video_clips
	ORDER BY start_time ASC
	`
	rows, err := d.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var clips []*VideoClip
	for rows.Next() {
		clip := &VideoClip{}
		var durSec int64
		var createdAtStr string
		err := rows.Scan(
			&clip.ID,
			&clip.FilePath,
			&clip.Filename,
			&clip.StartTime,
			&clip.EndTime,
			&durSec,
			&clip.FileSize,
			&createdAtStr,
		)
		if err != nil {
			return nil, err
		}
		clip.Duration = time.Duration(durSec) * time.Second
		clip.CreatedAt, _ = time.Parse("2006-01-02 15:04:05", createdAtStr)
		clips = append(clips, clip)
	}
	return clips, rows.Err()
}

func (d *Database) ClipExists(filePath string) (bool, error) {
	var count int
	err := d.db.QueryRow("SELECT COUNT(*) FROM video_clips WHERE file_path = ?", filePath).Scan(&count)
	return count > 0, err
}
