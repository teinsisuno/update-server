package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"updateserver/internal/store"
)

func (e *testEnv) postMultipart(path string, fields map[string]string, fileName string, fileContent []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if fileName != "" {
		fw, err := mw.CreateFormFile("file", fileName)
		if err == nil {
			fw.Write(fileContent)
		}
	}
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) uploadRelease(t *testing.T, cookie *http.Cookie, csrf, platform, version, fileName string, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	return e.postMultipart("/admin/apps/hris/releases", map[string]string{
		"_csrf": csrf, "platform": platform, "version": version, "notes": "catatan " + version,
	}, fileName, content, cookie)
}

func TestUploadRelease(t *testing.T) {
	e := newTestEnv(t)
	c, csrf := e.login(t)
	content := []byte("exe-content")

	rec := e.uploadRelease(t, c, csrf, "windows", "1.0.0", "app.exe", content)
	if rec.Code != 303 || rec.Header().Get("Location") != "/admin/apps/hris" {
		t.Fatalf("upload status=%d location=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	rel, err := e.st.GetRelease(e.app.ID, "windows", "1.0.0")
	if err != nil {
		t.Fatalf("release not stored: %v", err)
	}
	sum := sha256.Sum256(content)
	if rel.SHA256 != hex.EncodeToString(sum[:]) || rel.Size != int64(len(content)) || !rel.IsLatest {
		t.Fatalf("unexpected release: %+v", rel)
	}
	stored, err := os.ReadFile(filepath.Join(e.dir, "files", "hris", "windows", "1.0.0", "app.exe"))
	if err != nil || !bytes.Equal(stored, content) {
		t.Fatalf("stored file mismatch: %v", err)
	}

	detail := e.getWithCookie("/admin/apps/hris", c)
	body := detail.Body.String()
	if !strings.Contains(body, "1.0.0") || !strings.Contains(body, "/api/v1/apps/hris/windows/download/1.0.0") {
		t.Fatalf("detail page missing release info")
	}
}

func TestUploadRejectsBadVersionAndFile(t *testing.T) {
	e := newTestEnv(t)
	c, csrf := e.login(t)

	if rec := e.uploadRelease(t, c, csrf, "windows", "1.0-beta", "app.exe", []byte("x")); rec.Code != 400 {
		t.Fatalf("bad version status = %d, want 400", rec.Code)
	}
	if rels, _ := e.st.ListReleases(e.app.ID); len(rels) != 0 {
		t.Fatalf("bad version stored a release: %+v", rels)
	}
	if rec := e.uploadRelease(t, c, csrf, "windows", "1.0.0", "app.apk", []byte("x")); rec.Code != 400 {
		t.Fatalf("wrong extension status = %d, want 400", rec.Code)
	}
	if rec := e.uploadRelease(t, c, csrf, "web", "1.0.0", "site.txt", []byte("not a zip")); rec.Code != 400 {
		t.Fatalf("web non-zip status = %d, want 400", rec.Code)
	}

	e.svc.MaxUploadBytes = 1024
	big := bytes.Repeat([]byte("a"), 2048)
	rec := e.uploadRelease(t, c, csrf, "windows", "2.0.0", "big.exe", big)
	if rec.Code != 413 {
		t.Fatalf("too large status = %d, want 413 (body %s)", rec.Code, rec.Body.String())
	}
	if m := decodeJSON(t, rec); m["error"] != "file too large" {
		t.Fatalf("too large body = %v", m)
	}
	if rels, _ := e.st.ListReleases(e.app.ID); len(rels) != 0 {
		t.Fatalf("too large stored a release: %+v", rels)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.dir, "tmp")); len(entries) != 0 {
		t.Fatalf("tmp dir not empty: %v", entries)
	}
}

func TestUploadWebZip(t *testing.T) {
	e := newTestEnv(t)
	c, csrf := e.login(t)
	zipData := makeZip(t, map[string]string{"index.html": "<h1>web baru</h1>"})

	rec := e.uploadRelease(t, c, csrf, "web", "1.0.0", "site.zip", zipData)
	if rec.Code != 303 {
		t.Fatalf("web upload status = %d body=%s", rec.Code, rec.Body.String())
	}
	if b, err := os.ReadFile(filepath.Join(e.dir, "web", "hris", "index.html")); err != nil || !strings.Contains(string(b), "web baru") {
		t.Fatalf("web index not extracted: %v %q", err, b)
	}
	rec = e.get("/web/hris/version.json", nil)
	if rec.Code != 200 {
		t.Fatalf("version.json status = %d", rec.Code)
	}
	if m := decodeJSON(t, rec); m["version"] != "1.0.0" {
		t.Fatalf("version.json = %v", m)
	}
}

func TestSetLatestRelease(t *testing.T) {
	e := newTestEnv(t)
	c, csrf := e.login(t)
	if rec := e.uploadRelease(t, c, csrf, "windows", "1.0.0", "app.exe", []byte("v1")); rec.Code != 303 {
		t.Fatalf("upload 1: %d", rec.Code)
	}
	if rec := e.uploadRelease(t, c, csrf, "windows", "2.0.0", "app.exe", []byte("v2")); rec.Code != 303 {
		t.Fatalf("upload 2: %d", rec.Code)
	}
	r1, err := e.st.GetRelease(e.app.ID, "windows", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	rec := e.postForm("/admin/apps/hris/releases/"+itoa(r1.ID)+"/latest", url.Values{"_csrf": {csrf}}, c)
	if rec.Code != 303 {
		t.Fatalf("set latest status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = e.get("/api/v1/apps/hris/windows/latest?current=0.0.1", map[string]string{"X-API-Key": "upd_valid"})
	var resp struct {
		Latest  string `json:"latest"`
		Release *struct {
			Version string `json:"version"`
		} `json:"release"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Release == nil || resp.Release.Version != "1.0.0" || resp.Latest != "1.0.0" {
		t.Fatalf("latest api = %s", rec.Body.String())
	}
}

func TestDeleteRelease(t *testing.T) {
	e := newTestEnv(t)
	c, csrf := e.login(t)
	if rec := e.uploadRelease(t, c, csrf, "windows", "1.0.0", "app.exe", []byte("v1")); rec.Code != 303 {
		t.Fatalf("upload 1: %d", rec.Code)
	}
	if rec := e.uploadRelease(t, c, csrf, "windows", "2.0.0", "app.exe", []byte("v2")); rec.Code != 303 {
		t.Fatalf("upload 2: %d", rec.Code)
	}
	r2, _ := e.st.GetRelease(e.app.ID, "windows", "2.0.0")
	rec := e.postForm("/admin/apps/hris/releases/"+itoa(r2.ID)+"/delete", url.Values{"_csrf": {csrf}}, c)
	if rec.Code != 303 {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := e.st.GetRelease(e.app.ID, "windows", "2.0.0"); err == nil {
		t.Fatal("release still in store after delete")
	}
	if _, err := os.Stat(filepath.Join(e.dir, "files", "hris", "windows", "2.0.0", "app.exe")); !os.IsNotExist(err) {
		t.Fatalf("release file still exists: %v", err)
	}
	rec = e.get("/api/v1/apps/hris/windows/latest?current=0.0.1", map[string]string{"X-API-Key": "upd_valid"})
	if m := decodeJSON(t, rec); m["latest"] != "1.0.0" {
		t.Fatalf("latest after delete = %v", m)
	}

	r1, _ := e.st.GetRelease(e.app.ID, "windows", "1.0.0")
	rec = e.postForm("/admin/apps/hris/releases/"+itoa(r1.ID)+"/delete", url.Values{"_csrf": {csrf}}, c)
	if rec.Code != 303 {
		t.Fatalf("delete last status = %d", rec.Code)
	}
	rec = e.get("/api/v1/apps/hris/windows/latest?current=0.0.1", map[string]string{"X-API-Key": "upd_valid"})
	if m := decodeJSON(t, rec); m["has_update"] != false || m["release"] != nil {
		t.Fatalf("after deleting all releases: %v", m)
	}
}

func TestReleaseActionsWrongApp(t *testing.T) {
	e := newTestEnv(t)
	c, csrf := e.login(t)
	other := &store.App{Slug: "other", Name: "Other", APIKey: "upd_other", Active: true}
	if err := e.st.CreateApp(other); err != nil {
		t.Fatal(err)
	}
	rel, err := e.svc.SaveRelease(other, "windows", "1.0.0", "", "app.exe", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	if rec := e.postForm("/admin/apps/hris/releases/"+itoa(rel.ID)+"/latest", url.Values{"_csrf": {csrf}}, c); rec.Code != 404 {
		t.Fatalf("wrong-app latest status = %d, want 404", rec.Code)
	}
	if rec := e.postForm("/admin/apps/hris/releases/"+itoa(rel.ID)+"/delete", url.Values{"_csrf": {csrf}}, c); rec.Code != 404 {
		t.Fatalf("wrong-app delete status = %d, want 404", rec.Code)
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}

func TestAdminReleaseDownload(t *testing.T) {
	e := newTestEnv(t)
	c, csrf := e.login(t)
	content := []byte("admin-download-bytes")
	if rec := e.uploadRelease(t, c, csrf, "windows", "1.0.0", "app.exe", content); rec.Code != 303 {
		t.Fatalf("upload status = %d", rec.Code)
	}
	rel, err := e.st.GetRelease(e.app.ID, "windows", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	path := "/admin/apps/hris/releases/" + itoa(rel.ID) + "/download"

	if rec := e.get(path, nil); rec.Code != 303 || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("unauth download status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	rec := e.getWithCookie(path, c)
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), content) {
		t.Fatalf("admin download status=%d body=%q", rec.Code, rec.Body.String())
	}
	if disp := rec.Header().Get("Content-Disposition"); !strings.Contains(disp, "app.exe") {
		t.Fatalf("Content-Disposition = %q", disp)
	}

	other := &store.App{Slug: "other", Name: "Other", APIKey: "upd_other", Active: true}
	if err := e.st.CreateApp(other); err != nil {
		t.Fatal(err)
	}
	if rec := e.getWithCookie("/admin/apps/other/releases/"+itoa(rel.ID)+"/download", c); rec.Code != 404 {
		t.Fatalf("wrong-app download status = %d, want 404", rec.Code)
	}
}
