package update

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"updateserver/internal/store"
)

func newTestService(t *testing.T) (*Service, *store.App) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	svc := &Service{Store: st, DataDir: dir, MaxUploadBytes: 1 << 20}
	app := &store.App{Slug: "hris", Name: "HRIS", APIKey: "upd_test", Active: true}
	if err := st.CreateApp(app); err != nil {
		t.Fatalf("CreateApp: %v", err)
	}
	return svc, app
}

func makeZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLatestNoRelease(t *testing.T) {
	svc, app := newTestService(t)
	res, err := svc.Latest(app, "windows", "1.0.0")
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if res.HasUpdate || res.Release != nil || res.Latest != "" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestLatestCompare(t *testing.T) {
	svc, app := newTestService(t)
	content := []byte("binary-payload")
	sum := sha256.Sum256(content)
	if _, err := svc.SaveRelease(app, "windows", "1.10.0", "notes", "app.exe", bytes.NewReader(content)); err != nil {
		t.Fatalf("SaveRelease: %v", err)
	}

	res, err := svc.Latest(app, "windows", "1.9.0")
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if !res.HasUpdate || res.Latest != "1.10.0" || res.Release == nil || res.Release.Version != "1.10.0" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Release.File.DownloadURL != "/api/v1/apps/hris/windows/download/1.10.0" {
		t.Fatalf("download url = %q", res.Release.File.DownloadURL)
	}
	if res.Release.File.SHA256 != hex.EncodeToString(sum[:]) || res.Release.File.Size != int64(len(content)) || res.Release.File.Name != "app.exe" {
		t.Fatalf("file info mismatch: %+v", res.Release.File)
	}

	same, err := svc.Latest(app, "windows", "1.10.0")
	if err != nil {
		t.Fatal(err)
	}
	if same.HasUpdate || same.Release == nil {
		t.Fatalf("same version should have no update but keep release: %+v", same)
	}

	none, err := svc.Latest(app, "windows", "")
	if err != nil || !none.HasUpdate {
		t.Fatalf("empty current should have update: %+v, %v", none, err)
	}

	if _, err := svc.Latest(app, "windows", "v1.10.0"); !errors.Is(err, ErrBadVersion) {
		t.Fatalf("bad current err = %v, want ErrBadVersion", err)
	}
	if _, err := svc.Latest(app, "ios", "1.0.0"); !errors.Is(err, ErrBadPlatform) {
		t.Fatalf("bad platform err = %v, want ErrBadPlatform", err)
	}
}

func TestLatestWeb(t *testing.T) {
	svc, app := newTestService(t)
	zipData := makeZip(t, map[string]string{"index.html": "<h1>hi</h1>"})
	if _, err := svc.SaveRelease(app, "web", "1.0.0", "", "site.zip", bytes.NewReader(zipData)); err != nil {
		t.Fatalf("SaveRelease web: %v", err)
	}
	res, err := svc.Latest(app, "web", "0.9.0")
	if err != nil {
		t.Fatal(err)
	}
	if res.Release == nil || res.Release.File.DownloadURL != "/web/hris/" || res.Release.File.Name != "web" {
		t.Fatalf("unexpected web release info: %+v", res)
	}
}

func TestSaveRelease(t *testing.T) {
	svc, app := newTestService(t)
	content := []byte("exe-bytes")
	sum := sha256.Sum256(content)

	rel, err := svc.SaveRelease(app, "windows", "1.2.3", "rilis", "app.exe", bytes.NewReader(content))
	if err != nil {
		t.Fatalf("SaveRelease: %v", err)
	}
	if !rel.IsLatest || rel.Size != int64(len(content)) || rel.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("unexpected release: %+v", rel)
	}
	path := filepath.Join(svc.DataDir, "files", "hris", "windows", "1.2.3", "app.exe")
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("stored file mismatch: %q, %v", got, err)
	}

	if _, err := svc.SaveRelease(app, "windows", "1.2.4", "", "app.apk", strings.NewReader("x")); !errors.Is(err, ErrBadFile) {
		t.Fatalf("bad extension err = %v, want ErrBadFile", err)
	}
	if _, err := svc.SaveRelease(app, "windows", "1.2", "", "app.exe", strings.NewReader("x")); !errors.Is(err, ErrBadVersion) {
		t.Fatalf("bad version err = %v, want ErrBadVersion", err)
	}
	if _, err := svc.SaveRelease(app, "ios", "1.2.3", "", "app.exe", strings.NewReader("x")); !errors.Is(err, ErrBadPlatform) {
		t.Fatalf("bad platform err = %v, want ErrBadPlatform", err)
	}

	svc.MaxUploadBytes = 4
	if _, err := svc.SaveRelease(app, "windows", "1.2.5", "", "big.exe", strings.NewReader("too-many-bytes")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too large err = %v, want ErrTooLarge", err)
	}
	if _, err := os.Stat(filepath.Join(svc.DataDir, "files", "hris", "windows", "1.2.5")); !os.IsNotExist(err) {
		t.Fatal("oversized upload left file behind")
	}
	if entries, _ := os.ReadDir(filepath.Join(svc.DataDir, "tmp")); len(entries) != 0 {
		t.Fatalf("temp dir not empty: %v", entries)
	}
}

func TestSaveReleaseLinuxExtensions(t *testing.T) {
	svc, app := newTestService(t)
	for _, name := range []string{"app.tar.gz", "app.zip", "hris"} {
		v := map[string]string{"app.tar.gz": "1.0.0", "app.zip": "1.0.1", "hris": "1.0.2"}[name]
		if _, err := svc.SaveRelease(app, "linux", v, "", name, strings.NewReader("x")); err != nil {
			t.Errorf("linux %s rejected: %v", name, err)
		}
	}
	if _, err := svc.SaveRelease(app, "linux", "1.0.3", "", "app.exe", strings.NewReader("x")); !errors.Is(err, ErrBadFile) {
		t.Fatalf("linux .exe err = %v, want ErrBadFile", err)
	}
}

func readWebFile(t *testing.T, svc *Service, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(svc.DataDir, "web", "hris", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read web file %s: %v", rel, err)
	}
	return string(b)
}

func readWebVersion(t *testing.T, svc *Service) string {
	t.Helper()
	var v struct {
		Version     string `json:"version"`
		PublishedAt string `json:"published_at"`
	}
	if err := json.Unmarshal([]byte(readWebFile(t, svc, "version.json")), &v); err != nil {
		t.Fatalf("parse version.json: %v", err)
	}
	return v.Version
}

func TestWebDeployAndRollback(t *testing.T) {
	svc, app := newTestService(t)
	r1, err := svc.SaveRelease(app, "web", "1.0.0", "", "v1.zip", bytes.NewReader(makeZip(t, map[string]string{"index.html": "v1"})))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveRelease(app, "web", "2.0.0", "", "v2.zip", bytes.NewReader(makeZip(t, map[string]string{"index.html": "v2"}))); err != nil {
		t.Fatal(err)
	}
	if got := readWebFile(t, svc, "index.html"); got != "v2" {
		t.Fatalf("index = %q, want v2", got)
	}
	if got := readWebVersion(t, svc); got != "2.0.0" {
		t.Fatalf("version = %q, want 2.0.0", got)
	}

	if err := svc.SetLatest(app, r1.ID); err != nil {
		t.Fatalf("SetLatest rollback: %v", err)
	}
	if got := readWebFile(t, svc, "index.html"); got != "v1" {
		t.Fatalf("after rollback index = %q, want v1", got)
	}
	if got := readWebVersion(t, svc); got != "1.0.0" {
		t.Fatalf("after rollback version = %q, want 1.0.0", got)
	}

	if err := svc.DeleteRelease(app, r1.ID); err != nil {
		t.Fatalf("DeleteRelease latest: %v", err)
	}
	if got := readWebVersion(t, svc); got != "2.0.0" {
		t.Fatalf("after delete latest version = %q, want 2.0.0", got)
	}

	releases, _ := svc.Store.ListReleases(app.ID)
	if len(releases) != 1 {
		t.Fatalf("remaining releases = %d, want 1", len(releases))
	}
	if err := svc.DeleteRelease(app, releases[0].ID); err != nil {
		t.Fatalf("DeleteRelease last: %v", err)
	}
	if _, err := os.Stat(svc.WebDir("hris")); !os.IsNotExist(err) {
		t.Fatalf("web dir still exists after deleting all releases: %v", err)
	}
}

func TestWebZipSlipRejected(t *testing.T) {
	svc, app := newTestService(t)
	if _, err := svc.SaveRelease(app, "web", "1.0.0", "", "good.zip", bytes.NewReader(makeZip(t, map[string]string{"index.html": "old"}))); err != nil {
		t.Fatal(err)
	}

	badZips := map[string]map[string]string{
		"dotdot":   {"../evil.txt": "evil"},
		"absolute": {"/abs.txt": "evil"},
		"backslash": {"a\\b.txt": "evil"},
		"drive":    {"C:evil.txt": "evil"},
	}
	version := 1
	for name, entries := range badZips {
		version++
		v := "2.0." + string(rune('0'+version))
		_, err := svc.SaveRelease(app, "web", v, "", name+".zip", bytes.NewReader(makeZip(t, entries)))
		if !errors.Is(err, ErrBadFile) {
			t.Errorf("%s: err = %v, want ErrBadFile", name, err)
		}
	}
	if got := readWebFile(t, svc, "index.html"); got != "old" {
		t.Fatalf("existing web build changed: %q", got)
	}
	if got := readWebVersion(t, svc); got != "1.0.0" {
		t.Fatalf("version.json changed: %q", got)
	}
	if _, err := svc.Store.GetRelease(app.ID, "web", "2.0.3"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("bad release was stored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(svc.DataDir, "web", "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("zip slip wrote outside web dir")
	}
	if _, err := os.Stat(filepath.Join(svc.DataDir, "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("zip slip escaped data dir")
	}
}

func TestWebRejectedUploadKeepsRolledBackLatest(t *testing.T) {
	svc, app := newTestService(t)
	r1, err := svc.SaveRelease(app, "web", "1.0.0", "", "v1.zip", bytes.NewReader(makeZip(t, map[string]string{"index.html": "v1"})))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveRelease(app, "web", "2.0.0", "", "v2.zip", bytes.NewReader(makeZip(t, map[string]string{"index.html": "v2"}))); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetLatest(app, r1.ID); err != nil {
		t.Fatal(err)
	}

	// Rejected zip-slip upload must leave latest pointer and deployed build untouched.
	_, err = svc.SaveRelease(app, "web", "3.0.0", "", "bad.zip", bytes.NewReader(makeZip(t, map[string]string{"../evil.txt": "evil"})))
	if !errors.Is(err, ErrBadFile) {
		t.Fatalf("err = %v, want ErrBadFile", err)
	}
	// Corrupt (non-zip) upload likewise.
	_, err = svc.SaveRelease(app, "web", "3.0.1", "", "bad2.zip", strings.NewReader("not a zip"))
	if !errors.Is(err, ErrBadFile) {
		t.Fatalf("corrupt zip err = %v, want ErrBadFile", err)
	}

	latest, err := svc.Store.GetLatestRelease(app.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	if latest.Version != "1.0.0" {
		t.Fatalf("latest pointer moved to %s after rejected upload, want 1.0.0", latest.Version)
	}
	if got := readWebFile(t, svc, "index.html"); got != "v1" {
		t.Fatalf("deployed index = %q, want v1", got)
	}
	if got := readWebVersion(t, svc); got != "1.0.0" {
		t.Fatalf("version.json = %q, want 1.0.0", got)
	}
	if _, err := svc.Store.GetRelease(app.ID, "web", "3.0.0"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("rejected release stored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(svc.DataDir, "files", "hris", "web", "3.0.0", "bad.zip")); !os.IsNotExist(err) {
		t.Fatalf("rejected upload file left behind: %v", err)
	}
}
