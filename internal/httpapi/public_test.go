package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"updateserver/internal/auth"
	"updateserver/internal/config"
	"updateserver/internal/store"
	"updateserver/internal/update"
)

type testEnv struct {
	srv *Server
	st  *store.Store
	svc *update.Service
	cfg *config.Config
	app *store.App
	dir string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	hash, err := auth.HashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		ListenAddr:        config.DefaultListenAddr,
		DataDir:           dir,
		MaxUploadMB:       10,
		AdminUser:         "admin",
		AdminPasswordHash: hash,
		SessionSecret:     strings.Repeat("ab", 32),
		SessionHours:      24,
	}
	svc := &update.Service{Store: st, DataDir: dir, MaxUploadBytes: 1 << 20}
	sessions := auth.NewSessions([]byte(cfg.SessionSecret), time.Duration(cfg.SessionHours)*time.Hour)
	srv, err := New(st, svc, cfg, sessions)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	app := &store.App{Slug: "hris", Name: "HRIS", APIKey: "upd_valid", Active: true}
	if err := st.CreateApp(app); err != nil {
		t.Fatalf("CreateApp: %v", err)
	}
	return &testEnv{srv: srv, st: st, svc: svc, cfg: cfg, app: app, dir: dir}
}

func (e *testEnv) do(method, path string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) get(path string, headers map[string]string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path, nil, headers)
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode JSON %q: %v", rec.Body.String(), err)
	}
	return m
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
		io.WriteString(w, content)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestHealthz(t *testing.T) {
	e := newTestEnv(t)
	rec := e.get("/healthz", nil)
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if m := decodeJSON(t, rec); m["status"] != "ok" {
		t.Fatalf("body = %v", m)
	}
}

func TestLatestAuth(t *testing.T) {
	e := newTestEnv(t)
	if _, err := e.svc.SaveRelease(e.app, "windows", "1.0.0", "", "app.exe", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/apps/hris/windows/latest?current=0.1.0"

	if rec := e.get(path, nil); rec.Code != 401 {
		t.Fatalf("no key status = %d, want 401", rec.Code)
	}
	if rec := e.get(path, map[string]string{"X-API-Key": "wrong"}); rec.Code != 401 {
		t.Fatalf("wrong key status = %d, want 401", rec.Code)
	}
	if rec := e.get(path, map[string]string{"X-API-Key": "upd_valid"}); rec.Code != 200 {
		t.Fatalf("header key status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if rec := e.get(path+"&key=upd_valid", nil); rec.Code != 200 {
		t.Fatalf("query key status = %d, want 200", rec.Code)
	}

	e.app.Public = true
	if err := e.st.UpdateApp(e.app); err != nil {
		t.Fatal(err)
	}
	if rec := e.get(path, nil); rec.Code != 200 {
		t.Fatalf("public app status = %d, want 200", rec.Code)
	}
}

func TestLatestInactive(t *testing.T) {
	e := newTestEnv(t)
	e.app.Active = false
	if err := e.st.UpdateApp(e.app); err != nil {
		t.Fatal(err)
	}
	rec := e.get("/api/v1/apps/hris/windows/latest", map[string]string{"X-API-Key": "upd_valid"})
	if rec.Code != 404 {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if m := decodeJSON(t, rec); m["error"] != "not found" {
		t.Fatalf("body = %v, want error not found", m)
	}
}

func TestLatestContract(t *testing.T) {
	e := newTestEnv(t)
	content := []byte("payload")
	if _, err := e.svc.SaveRelease(e.app, "windows", "1.2.0", "catatan", "app.exe", bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	h := map[string]string{"X-API-Key": "upd_valid"}

	rec := e.get("/api/v1/apps/hris/windows/latest?current=1.0.0", h)
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	m := decodeJSON(t, rec)
	if m["has_update"] != true || m["latest"] != "1.2.0" || m["current"] != "1.0.0" || m["app"] != "hris" {
		t.Fatalf("unexpected response: %v", m)
	}
	rel := m["release"].(map[string]any)
	file := rel["file"].(map[string]any)
	if file["name"] != "app.exe" || file["size"] != float64(len(content)) || file["sha256"] == "" {
		t.Fatalf("unexpected file info: %v", file)
	}
	if file["download_url"] != "/api/v1/apps/hris/windows/download/1.2.0" {
		t.Fatalf("download_url = %v", file["download_url"])
	}

	if rec := e.get("/api/v1/apps/hris/windows/latest?current=1.2.0", h); decodeJSON(t, rec)["has_update"] != false {
		t.Fatalf("same version should report has_update=false: %s", rec.Body.String())
	}
	if rec := e.get("/api/v1/apps/hris/windows/latest?current=bad", h); rec.Code != 400 || decodeJSON(t, rec)["error"] != "invalid version" {
		t.Fatalf("bad current: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.get("/api/v1/apps/nope/windows/latest", h); rec.Code != 404 {
		t.Fatalf("missing app status = %d, want 404", rec.Code)
	}
	if rec := e.get("/api/v1/apps/hris/ios/latest", h); rec.Code != 400 || decodeJSON(t, rec)["error"] != "invalid platform" {
		t.Fatalf("bad platform: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.get("/api/v1/apps/hris/windows/latest", h); rec.Code != 200 || decodeJSON(t, rec)["has_update"] != true {
		t.Fatalf("no current should report has_update=true: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDownload(t *testing.T) {
	e := newTestEnv(t)
	content := []byte("0123456789")
	if _, err := e.svc.SaveRelease(e.app, "windows", "1.0.0", "", "app.exe", bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	h := map[string]string{"X-API-Key": "upd_valid"}
	path := "/api/v1/apps/hris/windows/download/1.0.0"

	rec := e.get(path, h)
	if rec.Code != 200 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if disp := rec.Header().Get("Content-Disposition"); !strings.Contains(disp, "app.exe") {
		t.Fatalf("Content-Disposition = %q", disp)
	}
	if !bytes.Equal(rec.Body.Bytes(), content) {
		t.Fatalf("body = %q", rec.Body.String())
	}

	rng := e.get(path, map[string]string{"X-API-Key": "upd_valid", "Range": "bytes=0-3"})
	if rng.Code != 206 || rng.Body.String() != "0123" {
		t.Fatalf("range status = %d body=%q", rng.Code, rng.Body.String())
	}
	if rec := e.get("/api/v1/apps/hris/windows/download/9.9.9", h); rec.Code != 404 {
		t.Fatalf("missing version status = %d, want 404", rec.Code)
	}
	if rec := e.get(path, nil); rec.Code != 401 {
		t.Fatalf("no key status = %d, want 401", rec.Code)
	}
}

func TestWebServing(t *testing.T) {
	e := newTestEnv(t)
	zipData := makeZip(t, map[string]string{"index.html": "<h1>web</h1>", "assets/app.js": "console.log(1)"})
	if _, err := e.svc.SaveRelease(e.app, "web", "3.1.0", "", "site.zip", bytes.NewReader(zipData)); err != nil {
		t.Fatal(err)
	}

	rec := e.get("/web/hris/", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<h1>web</h1>") {
		t.Fatalf("web root: %d %q", rec.Code, rec.Body.String())
	}
	rec = e.get("/web/hris/version.json", nil)
	if rec.Code != 200 || decodeJSON(t, rec)["version"] != "3.1.0" {
		t.Fatalf("version.json: %d %q", rec.Code, rec.Body.String())
	}
	rec = e.get("/web/hris/assets/app.js", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("asset: %d %q", rec.Code, rec.Body.String())
	}

	if rec := e.get("/web/hris/../../secret.txt", nil); rec.Code != 404 && rec.Code != 301 && rec.Code != 302 && rec.Code != 307 {
		t.Fatalf("traversal status = %d, want 404/redirect", rec.Code)
	}

	e.app.Active = false
	if err := e.st.UpdateApp(e.app); err != nil {
		t.Fatal(err)
	}
	if rec := e.get("/web/hris/", nil); rec.Code != 404 {
		t.Fatalf("inactive web status = %d, want 404", rec.Code)
	}
}
