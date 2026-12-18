package updateclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Config struct {
	BaseURL        string
	AppSlug        string
	Platform       string
	CurrentVersion string
	APIKey         string
	HTTPClient     *http.Client
}

type Client struct {
	cfg Config
	hc  *http.Client
}

func New(cfg Config) *Client {
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{cfg: cfg, hc: hc}
}

func (c *Client) baseURL() string {
	return strings.TrimRight(c.cfg.BaseURL, "/")
}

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

type UpdateInfo struct {
	App       string       `json:"app"`
	Platform  string       `json:"platform"`
	Current   string       `json:"current"`
	Latest    string       `json:"latest"`
	HasUpdate bool         `json:"has_update"`
	Release   *ReleaseInfo `json:"release"`
}

type PreparedUpdate struct {
	Version  string
	FilePath string
	Release  *ReleaseInfo
}

func (c *Client) Check(ctx context.Context) (*UpdateInfo, error) {
	u := fmt.Sprintf("%s/api/v1/apps/%s/%s/latest?current=%s",
		c.baseURL(), url.PathEscape(c.cfg.AppSlug), url.PathEscape(c.cfg.Platform), url.QueryEscape(c.cfg.CurrentVersion))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if c.cfg.APIKey != "" {
		req.Header.Set("X-API-Key", c.cfg.APIKey)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update check failed: HTTP %d", resp.StatusCode)
	}
	var info UpdateInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("decode update response: %w", err)
	}
	return &info, nil
}

func (c *Client) Download(ctx context.Context, info *UpdateInfo, destPath string, progress func(done, total int64)) (*PreparedUpdate, error) {
	if info == nil || !info.HasUpdate || info.Release == nil {
		return nil, errors.New("no update to download")
	}
	if info.Release.File.SHA256 == "" {
		return nil, errors.New("release has no sha256")
	}
	dl := info.Release.File.DownloadURL
	if dl == "" {
		return nil, errors.New("release has no download url")
	}
	if !strings.HasPrefix(dl, "http://") && !strings.HasPrefix(dl, "https://") {
		dl = c.baseURL() + "/" + strings.TrimLeft(dl, "/")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dl, nil)
	if err != nil {
		return nil, err
	}
	if c.cfg.APIKey != "" {
		req.Header.Set("X-API-Key", c.cfg.APIKey)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	if dir := filepath.Dir(destPath); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	tmpPath := destPath + ".tmp"
	f, err := os.Create(tmpPath)
	if err != nil {
		return nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpPath)
		}
	}()

	total := info.Release.File.Size
	if total <= 0 {
		total = resp.ContentLength
	}
	if total < 0 {
		total = 0
	}
	body := io.Reader(resp.Body)
	if info.Release.File.Size > 0 {
		// Never write more than the declared size plus one byte; a larger
		// response fails the size check below without filling the disk.
		body = io.LimitReader(resp.Body, info.Release.File.Size+1)
	}
	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var done int64
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return nil, werr
			}
			hasher.Write(buf[:n])
			done += int64(n)
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return nil, rerr
		}
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if info.Release.File.Size > 0 && done != info.Release.File.Size {
		return nil, fmt.Errorf("size mismatch: got %d, want %d", done, info.Release.File.Size)
	}
	gotSum := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotSum, info.Release.File.SHA256) {
		return nil, fmt.Errorf("sha256 mismatch: got %s, want %s", gotSum, info.Release.File.SHA256)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return nil, err
	}
	cleanup = false
	return &PreparedUpdate{Version: info.Latest, FilePath: destPath, Release: info.Release}, nil
}
