package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"updateserver/internal/semver"
	"updateserver/internal/store"
)

var (
	ErrBadPlatform = errors.New("invalid platform")
	ErrBadVersion  = errors.New("invalid version")
	ErrBadFile     = errors.New("invalid file")
	ErrTooLarge    = errors.New("file too large")
)

type FileInfo struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	DownloadURL string `json:"download_url"`
}

type ReleaseInfo struct {
	Version     string    `json:"version"`
	Notes       string    `json:"notes"`
	PublishedAt time.Time `json:"published_at"`
	File        FileInfo  `json:"file"`
}

type CheckResult struct {
	App       string       `json:"app"`
	Platform  string       `json:"platform"`
	Current   string       `json:"current"`
	Latest    string       `json:"latest"`
	HasUpdate bool         `json:"has_update"`
	Release   *ReleaseInfo `json:"release"`
}

type Service struct {
	Store          *store.Store
	DataDir        string
	MaxUploadBytes int64
}

func validPlatform(p string) bool {
	switch p {
	case "windows", "linux", "android", "web":
		return true
	}
	return false
}

func validFileForPlatform(platform, filename string) bool {
	lower := strings.ToLower(filename)
	switch platform {
	case "windows":
		return strings.HasSuffix(lower, ".exe") || strings.HasSuffix(lower, ".zip") || strings.HasSuffix(lower, ".msi")
	case "linux":
		return strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".zip") || filepath.Ext(filename) == ""
	case "android":
		return strings.HasSuffix(lower, ".apk")
	case "web":
		return strings.HasSuffix(lower, ".zip")
	}
	return false
}

func (s *Service) FilePath(appSlug string, r *store.Release) string {
	return filepath.Join(s.DataDir, "files", appSlug, r.Platform, r.Version, r.Filename)
}

func (s *Service) WebDir(slug string) string {
	return filepath.Join(s.DataDir, "web", slug)
}

func (s *Service) Latest(app *store.App, platform, current string) (*CheckResult, error) {
	if !validPlatform(platform) {
		return nil, ErrBadPlatform
	}
	var curVer semver.Version
	if current != "" {
		v, err := semver.Parse(current)
		if err != nil {
			return nil, ErrBadVersion
		}
		curVer = v
	}
	res := &CheckResult{App: app.Slug, Platform: platform, Current: current}

	rel, err := s.Store.GetLatestRelease(app.ID, platform)
	if errors.Is(err, store.ErrNotFound) {
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	latestVer, err := semver.Parse(rel.Version)
	if err != nil {
		return nil, fmt.Errorf("stored release has invalid version %q: %w", rel.Version, err)
	}
	res.Latest = rel.Version
	res.HasUpdate = current == "" || semver.Compare(latestVer, curVer) > 0

	fi := FileInfo{}
	if platform == "web" {
		fi.Name = "web"
		fi.DownloadURL = "/web/" + app.Slug + "/"
	} else {
		fi.Name = rel.Filename
		fi.Size = rel.Size
		fi.SHA256 = rel.SHA256
		fi.DownloadURL = fmt.Sprintf("/api/v1/apps/%s/%s/download/%s", app.Slug, platform, rel.Version)
	}
	res.Release = &ReleaseInfo{
		Version:     rel.Version,
		Notes:       rel.Notes,
		PublishedAt: rel.CreatedAt,
		File:        fi,
	}
	return res, nil
}

func (s *Service) SaveRelease(app *store.App, platform, version, notes, filename string, r io.Reader) (*store.Release, error) {
	if !validPlatform(platform) {
		return nil, ErrBadPlatform
	}
	if _, err := semver.Parse(version); err != nil {
		return nil, ErrBadVersion
	}
	name := filepath.Base(strings.ReplaceAll(filename, "\\", "/"))
	if name == "" || name == "." || name == ".." || name == string(filepath.Separator) {
		return nil, ErrBadFile
	}
	if !validFileForPlatform(platform, name) {
		return nil, ErrBadFile
	}
	if _, err := s.Store.GetRelease(app.ID, platform, version); err == nil {
		return nil, store.ErrConflict
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	tmpDir := filepath.Join(s.DataDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, err
	}
	tmpFile, err := os.CreateTemp(tmpDir, "upload-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	limit := s.MaxUploadBytes
	if limit <= 0 {
		limit = 1 << 62
	}
	n, err := io.Copy(io.MultiWriter(tmpFile, hasher), io.LimitReader(r, limit+1))
	closeErr := tmpFile.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if n > limit {
		return nil, ErrTooLarge
	}

	finalPath := s.FilePath(app.Slug, &store.Release{Platform: platform, Version: version, Filename: name})
	if _, err := os.Stat(finalPath); err == nil {
		return nil, store.ErrConflict
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return nil, err
	}
	cleanupTmp = false

	rel := &store.Release{
		AppID:    app.ID,
		Platform: platform,
		Version:  version,
		Notes:    notes,
		Filename: name,
		Size:     n,
		SHA256:   hex.EncodeToString(hasher.Sum(nil)),
	}

	var stage *webStage
	if platform == "web" {
		// Validate and extract before touching the database so a rejected
		// upload leaves the previous release and latest pointer untouched.
		st, err := stageWeb(s.DataDir, app.Slug, finalPath, version, time.Now().UTC())
		if err != nil {
			os.Remove(finalPath)
			return nil, err
		}
		stage = st
		defer stage.discard()
	}

	var prevLatestID int64
	if platform == "web" {
		if prev, err := s.Store.GetLatestRelease(app.ID, platform); err == nil {
			prevLatestID = prev.ID
		}
	}
	if err := s.Store.CreateRelease(rel); err != nil {
		os.Remove(finalPath)
		return nil, err
	}
	if platform == "web" {
		if err := stage.commit(); err != nil {
			s.Store.DeleteRelease(rel.ID)
			if prevLatestID != 0 {
				s.Store.SetLatestRelease(app.ID, prevLatestID)
			}
			os.Remove(finalPath)
			return nil, err
		}
	}
	return rel, nil
}

func (s *Service) SetLatest(app *store.App, releaseID int64) error {
	if err := s.Store.SetLatestRelease(app.ID, releaseID); err != nil {
		return err
	}
	rel, err := s.Store.GetReleaseByID(releaseID)
	if err != nil {
		return err
	}
	if rel.Platform == "web" {
		return extractWeb(s.DataDir, app.Slug, s.FilePath(app.Slug, rel), rel.Version, rel.CreatedAt)
	}
	return nil
}

func (s *Service) DeleteRelease(app *store.App, releaseID int64) error {
	rel, err := s.Store.GetReleaseByID(releaseID)
	if err != nil {
		return err
	}
	if rel.AppID != app.ID {
		return store.ErrNotFound
	}
	deleted, err := s.Store.DeleteRelease(releaseID)
	if err != nil {
		return err
	}
	os.Remove(s.FilePath(app.Slug, deleted))
	if deleted.Platform == "web" {
		latest, err := s.Store.GetLatestRelease(app.ID, "web")
		if errors.Is(err, store.ErrNotFound) {
			return os.RemoveAll(s.WebDir(app.Slug))
		}
		if err != nil {
			return err
		}
		return extractWeb(s.DataDir, app.Slug, s.FilePath(app.Slug, latest), latest.Version, latest.CreatedAt)
	}
	return nil
}
