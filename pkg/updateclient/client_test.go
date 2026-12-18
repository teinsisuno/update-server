package updateclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestCheckSendsVersionAndKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/apps/hris/windows/latest" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("current"); got != "1.0.0" {
			t.Errorf("current = %q, want 1.0.0", got)
		}
		if got := r.Header.Get("X-API-Key"); got != "upd_x" {
			t.Errorf("X-API-Key = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"app": "hris", "platform": "windows", "current": "1.0.0", "latest": "1.2.0",
			"has_update": true,
			"release": map[string]any{
				"version": "1.2.0", "notes": "fix", "published_at": "2026-01-02T03:04:05Z",
				"file": map[string]any{"name": "app.exe", "size": 3, "sha256": "abc", "download_url": "/dl/1.2.0"},
			},
		})
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL, AppSlug: "hris", Platform: "windows", CurrentVersion: "1.0.0", APIKey: "upd_x"})
	info, err := c.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !info.HasUpdate || info.Latest != "1.2.0" || info.Release == nil || info.Release.File.DownloadURL != "/dl/1.2.0" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestCheckNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, AppSlug: "hris", Platform: "windows", CurrentVersion: "1.0.0"})
	if _, err := c.Check(context.Background()); err == nil {
		t.Fatal("expected error on 404")
	}
}

func TestDownloadVerifiesAndRenames(t *testing.T) {
	content := []byte("new-binary-content")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(content)
	}))
	defer srv.Close()

	info := &UpdateInfo{
		App: "hris", Platform: "windows", Latest: "2.0.0", HasUpdate: true,
		Release: &ReleaseInfo{
			Version: "2.0.0",
			File: FileInfo{
				Name: "app.exe", Size: int64(len(content)), SHA256: shaHex(content), DownloadURL: srv.URL + "/dl/app.exe",
			},
		},
	}
	dest := filepath.Join(t.TempDir(), "sub", "app.exe")
	progressCalls := 0
	prep, err := New(Config{BaseURL: srv.URL}).Download(context.Background(), info, dest, func(done, total int64) {
		progressCalls++
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if prep.Version != "2.0.0" || prep.FilePath != dest {
		t.Fatalf("unexpected prepared: %+v", prep)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != string(content) {
		t.Fatalf("dest content mismatch: %q, %v", got, err)
	}
	if progressCalls == 0 {
		t.Fatal("progress callback not called")
	}
	if _, err := os.Stat(dest + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp file left behind")
	}
}

func TestDownloadMismatchRemovesTemp(t *testing.T) {
	content := []byte("actual-content")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(content)
	}))
	defer srv.Close()

	info := &UpdateInfo{
		App: "hris", Platform: "windows", Latest: "2.0.0", HasUpdate: true,
		Release: &ReleaseInfo{Version: "2.0.0", File: FileInfo{
			Name: "app.exe", Size: int64(len(content)), SHA256: shaHex([]byte("different")), DownloadURL: srv.URL + "/dl/app.exe",
		}},
	}
	dest := filepath.Join(t.TempDir(), "app.exe")
	if _, err := New(Config{BaseURL: srv.URL}).Download(context.Background(), info, dest, nil); err == nil {
		t.Fatal("expected checksum error")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("dest should not exist after failed download")
	}
	if _, err := os.Stat(dest + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp should not exist after failed download")
	}

	// Size mismatch must also fail and clean up.
	info.Release.File.SHA256 = shaHex(content)
	info.Release.File.Size = int64(len(content)) + 10
	if _, err := New(Config{BaseURL: srv.URL}).Download(context.Background(), info, dest, nil); err == nil {
		t.Fatal("expected size error")
	}
	if _, err := os.Stat(dest + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp should not exist after size mismatch")
	}
}

func TestDownloadResolvesRelativeURL(t *testing.T) {
	content := []byte("relative-file")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/apps/hris/windows/download/1.0.0" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("X-API-Key") != "upd_x" {
			t.Errorf("missing api key header: %q", r.Header.Get("X-API-Key"))
		}
		w.Write(content)
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL + "/", AppSlug: "hris", Platform: "windows", CurrentVersion: "0.9.0", APIKey: "upd_x"})
	info := &UpdateInfo{
		App: "hris", Platform: "windows", Latest: "1.0.0", HasUpdate: true,
		Release: &ReleaseInfo{Version: "1.0.0", File: FileInfo{
			Name: "app.exe", Size: int64(len(content)), SHA256: shaHex(content),
			DownloadURL: "/api/v1/apps/hris/windows/download/1.0.0",
		}},
	}
	dest := filepath.Join(t.TempDir(), "app.exe")
	if _, err := c.Download(context.Background(), info, dest, nil); err != nil {
		t.Fatalf("Download: %v", err)
	}
	got, _ := os.ReadFile(dest)
	if string(got) != string(content) {
		t.Fatalf("content = %q", got)
	}
	_ = strings.TrimSpace
}

func TestDownloadRejectsMissingSHA(t *testing.T) {
	content := []byte("unsigned-content")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(content)
	}))
	defer srv.Close()

	info := &UpdateInfo{
		App: "hris", Platform: "windows", Latest: "2.0.0", HasUpdate: true,
		Release: &ReleaseInfo{Version: "2.0.0", File: FileInfo{
			Name: "app.exe", Size: int64(len(content)), SHA256: "", DownloadURL: srv.URL + "/dl/app.exe",
		}},
	}
	dest := filepath.Join(t.TempDir(), "app.exe")
	if _, err := New(Config{BaseURL: srv.URL}).Download(context.Background(), info, dest, nil); err == nil {
		t.Fatal("expected error when release has no sha256")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("dest should not exist when sha256 missing")
	}
	if _, err := os.Stat(dest + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp should not exist when sha256 missing")
	}
}

func TestDownloadRejectsOversizedResponse(t *testing.T) {
	content := bytes.Repeat([]byte("x"), 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(content)
	}))
	defer srv.Close()

	info := &UpdateInfo{
		App: "hris", Platform: "windows", Latest: "2.0.0", HasUpdate: true,
		Release: &ReleaseInfo{Version: "2.0.0", File: FileInfo{
			Name: "app.exe", Size: 10, SHA256: shaHex(content[:10]), DownloadURL: srv.URL + "/dl/app.exe",
		}},
	}
	dest := filepath.Join(t.TempDir(), "app.exe")
	if _, err := New(Config{BaseURL: srv.URL}).Download(context.Background(), info, dest, nil); err == nil {
		t.Fatal("expected size mismatch error")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("dest should not exist after oversized response")
	}
	if _, err := os.Stat(dest + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp should not exist after oversized response")
	}
}
