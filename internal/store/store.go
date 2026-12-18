package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"updateserver/internal/semver"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

type App struct {
	ID          int64
	Slug        string
	Name        string
	Description string
	APIKey      string
	Public      bool
	Active      bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Release struct {
	ID        int64
	AppID     int64
	Platform  string
	Version   string
	Notes     string
	Filename  string
	Size      int64
	SHA256    string
	IsLatest  bool
	CreatedAt time.Time
}

type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS apps (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  slug TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  api_key TEXT NOT NULL,
  public INTEGER NOT NULL DEFAULT 0,
  active INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS releases (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  app_id INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  platform TEXT NOT NULL,
  version TEXT NOT NULL,
  notes TEXT NOT NULL DEFAULT '',
  filename TEXT NOT NULL,
  size INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  is_latest INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  UNIQUE(app_id, platform, version)
);
`

func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func now() time.Time { return time.Now().UTC() }

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func isUniqueErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func (s *Store) CreateApp(a *App) error {
	t := now()
	a.CreatedAt, a.UpdatedAt = t, t
	res, err := s.db.Exec(
		`INSERT INTO apps (slug, name, description, api_key, public, active, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Slug, a.Name, a.Description, a.APIKey, a.Public, a.Active, formatTime(t), formatTime(t),
	)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	a.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) GetAppBySlug(slug string) (*App, error) {
	return s.scanApp(s.db.QueryRow(
		`SELECT id, slug, name, description, api_key, public, active, created_at, updated_at
		 FROM apps WHERE slug = ?`, slug))
}

func (s *Store) GetAppByID(id int64) (*App, error) {
	return s.scanApp(s.db.QueryRow(
		`SELECT id, slug, name, description, api_key, public, active, created_at, updated_at
		 FROM apps WHERE id = ?`, id))
}

func (s *Store) scanApp(row *sql.Row) (*App, error) {
	var a App
	var created, updated string
	err := row.Scan(&a.ID, &a.Slug, &a.Name, &a.Description, &a.APIKey, &a.Public, &a.Active, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.CreatedAt, a.UpdatedAt = parseTime(created), parseTime(updated)
	return &a, nil
}

func (s *Store) ListApps() ([]App, error) {
	rows, err := s.db.Query(
		`SELECT id, slug, name, description, api_key, public, active, created_at, updated_at
		 FROM apps ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var apps []App
	for rows.Next() {
		var a App
		var created, updated string
		if err := rows.Scan(&a.ID, &a.Slug, &a.Name, &a.Description, &a.APIKey, &a.Public, &a.Active, &created, &updated); err != nil {
			return nil, err
		}
		a.CreatedAt, a.UpdatedAt = parseTime(created), parseTime(updated)
		apps = append(apps, a)
	}
	return apps, rows.Err()
}

func (s *Store) UpdateApp(a *App) error {
	a.UpdatedAt = now()
	res, err := s.db.Exec(
		`UPDATE apps SET slug=?, name=?, description=?, api_key=?, public=?, active=?, updated_at=? WHERE id=?`,
		a.Slug, a.Name, a.Description, a.APIKey, a.Public, a.Active, formatTime(a.UpdatedAt), a.ID,
	)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) HasReleases(appID int64) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM releases WHERE app_id = ?`, appID).Scan(&n)
	return n > 0, err
}

func (s *Store) CreateRelease(r *Release) error {
	t := now()
	r.CreatedAt = t
	r.IsLatest = true
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE releases SET is_latest = 0 WHERE app_id = ? AND platform = ?`, r.AppID, r.Platform); err != nil {
		return err
	}
	res, err := tx.Exec(
		`INSERT INTO releases (app_id, platform, version, notes, filename, size, sha256, is_latest, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)`,
		r.AppID, r.Platform, r.Version, r.Notes, r.Filename, r.Size, r.SHA256, formatTime(t),
	)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	r.ID, _ = res.LastInsertId()
	return tx.Commit()
}

const releaseCols = `id, app_id, platform, version, notes, filename, size, sha256, is_latest, created_at`

func scanRelease(sc interface{ Scan(...any) error }) (*Release, error) {
	var r Release
	var created string
	err := sc.Scan(&r.ID, &r.AppID, &r.Platform, &r.Version, &r.Notes, &r.Filename, &r.Size, &r.SHA256, &r.IsLatest, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.CreatedAt = parseTime(created)
	return &r, nil
}

func (s *Store) GetLatestRelease(appID int64, platform string) (*Release, error) {
	return scanRelease(s.db.QueryRow(
		`SELECT `+releaseCols+` FROM releases WHERE app_id = ? AND platform = ? AND is_latest = 1`, appID, platform))
}

func (s *Store) GetRelease(appID int64, platform, version string) (*Release, error) {
	return scanRelease(s.db.QueryRow(
		`SELECT `+releaseCols+` FROM releases WHERE app_id = ? AND platform = ? AND version = ?`, appID, platform, version))
}

func (s *Store) GetReleaseByID(id int64) (*Release, error) {
	return scanRelease(s.db.QueryRow(`SELECT `+releaseCols+` FROM releases WHERE id = ?`, id))
}

func (s *Store) ListReleases(appID int64) ([]Release, error) {
	rows, err := s.db.Query(
		`SELECT `+releaseCols+` FROM releases WHERE app_id = ? ORDER BY created_at DESC, id DESC`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Release
	for rows.Next() {
		var r Release
		var created string
		if err := rows.Scan(&r.ID, &r.AppID, &r.Platform, &r.Version, &r.Notes, &r.Filename, &r.Size, &r.SHA256, &r.IsLatest, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = parseTime(created)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) SetLatestRelease(appID, releaseID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := scanRelease(tx.QueryRow(`SELECT `+releaseCols+` FROM releases WHERE id = ?`, releaseID))
	if err != nil {
		return err
	}
	if r.AppID != appID {
		return ErrNotFound
	}
	if _, err := tx.Exec(`UPDATE releases SET is_latest = 0 WHERE app_id = ? AND platform = ?`, r.AppID, r.Platform); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE releases SET is_latest = 1 WHERE id = ?`, releaseID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteRelease(releaseID int64) (*Release, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	r, err := scanRelease(tx.QueryRow(`SELECT `+releaseCols+` FROM releases WHERE id = ?`, releaseID))
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM releases WHERE id = ?`, releaseID); err != nil {
		return nil, err
	}
	if r.IsLatest {
		rows, err := tx.Query(`SELECT `+releaseCols+` FROM releases WHERE app_id = ? AND platform = ?`, r.AppID, r.Platform)
		if err != nil {
			return nil, err
		}
		var remaining []*Release
		for rows.Next() {
			rem, err := scanRelease(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			remaining = append(remaining, rem)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		var best *Release
		var bestVer semver.Version
		for _, rem := range remaining {
			v, err := semver.Parse(rem.Version)
			if err != nil {
				continue
			}
			if best == nil || semver.Compare(v, bestVer) > 0 {
				best, bestVer = rem, v
			}
		}
		if best != nil {
			if _, err := tx.Exec(`UPDATE releases SET is_latest = 1 WHERE id = ?`, best.ID); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r, nil
}
