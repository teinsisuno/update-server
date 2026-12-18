package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"updateserver/internal/auth"
	"updateserver/internal/store"
)

func (e *testEnv) postForm(path string, vals url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(vals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) getWithCookie(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func findSessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.Value != "" {
			return c
		}
	}
	return nil
}

func (e *testEnv) login(t *testing.T) (*http.Cookie, string) {
	t.Helper()
	rec := e.postForm("/admin/login", url.Values{"user": {"admin"}, "password": {"secret"}}, nil)
	if rec.Code != 303 || rec.Header().Get("Location") != "/admin" {
		t.Fatalf("login status=%d location=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	c := findSessionCookie(rec)
	if c == nil {
		t.Fatal("login did not set session cookie")
	}
	return c, e.srv.Sessions.CSRF(c.Value)
}

func TestAdminRequiresLogin(t *testing.T) {
	e := newTestEnv(t)
	rec := e.get("/admin/", nil)
	if rec.Code != 303 || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("status=%d location=%q, want 303 /admin/login", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAdminLoginLogout(t *testing.T) {
	e := newTestEnv(t)

	rec := e.postForm("/admin/login", url.Values{"user": {"admin"}, "password": {"wrong"}}, nil)
	if rec.Code != 401 {
		t.Fatalf("wrong password status = %d, want 401", rec.Code)
	}

	c, csrf := e.login(t)
	if rec := e.getWithCookie("/admin/", c); rec.Code != 200 {
		t.Fatalf("admin list status = %d, want 200", rec.Code)
	}

	if rec := e.postForm("/admin/logout", url.Values{}, c); rec.Code != 403 {
		t.Fatalf("logout without csrf status = %d, want 403", rec.Code)
	}

	rec = e.postForm("/admin/logout", url.Values{"_csrf": {csrf}}, c)
	if rec.Code != 303 || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("logout status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	cleared := false
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == auth.SessionCookieName && (ck.MaxAge < 0 || ck.Value == "") {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("logout did not clear session cookie")
	}
}

func TestCreateApp(t *testing.T) {
	e := newTestEnv(t)
	c, csrf := e.login(t)

	rec := e.postForm("/admin/apps", url.Values{
		"_csrf": {csrf}, "name": {"HRIS Desktop"}, "slug": {""}, "description": {"aplikasi HRIS"},
	}, c)
	if rec.Code != 303 || rec.Header().Get("Location") != "/admin/apps/hris-desktop" {
		t.Fatalf("create status=%d location=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	app, err := e.st.GetAppBySlug("hris-desktop")
	if err != nil {
		t.Fatalf("created app not found: %v", err)
	}
	if !strings.HasPrefix(app.APIKey, "upd_") || !app.Active || app.Public {
		t.Fatalf("unexpected app fields: %+v", app)
	}

	before, _ := e.st.ListApps()
	rec = e.postForm("/admin/apps", url.Values{"_csrf": {csrf}, "name": {"Dup"}, "slug": {"hris-desktop"}}, c)
	if rec.Code != 400 {
		t.Fatalf("duplicate slug status = %d, want 400", rec.Code)
	}
	after, _ := e.st.ListApps()
	if len(after) != len(before) {
		t.Fatalf("duplicate slug created app: %d -> %d", len(before), len(after))
	}

	rec = e.postForm("/admin/apps", url.Values{"_csrf": {csrf}, "name": {"X"}, "slug": {"A B"}}, c)
	if rec.Code != 400 {
		t.Fatalf("invalid slug status = %d, want 400", rec.Code)
	}
}

func TestEditApp(t *testing.T) {
	e := newTestEnv(t)
	c, csrf := e.login(t)

	rec := e.postForm("/admin/apps/hris/edit", url.Values{
		"_csrf": {csrf}, "name": {"HRIS Baru"}, "slug": {"hris"}, "description": {"desc baru"},
		"public": {"1"}, "active": {"1"},
	}, c)
	if rec.Code != 303 {
		t.Fatalf("edit status = %d body=%s", rec.Code, rec.Body.String())
	}
	app, _ := e.st.GetAppBySlug("hris")
	if app.Name != "HRIS Baru" || app.Description != "desc baru" || !app.Public || !app.Active {
		t.Fatalf("edit not applied: %+v", app)
	}

	// Unchecking active.
	rec = e.postForm("/admin/apps/hris/edit", url.Values{
		"_csrf": {csrf}, "name": {"HRIS Baru"}, "slug": {"hris"}, "description": {"desc baru"}, "public": {"1"},
	}, c)
	if rec.Code != 303 {
		t.Fatalf("edit uncheck active status = %d", rec.Code)
	}
	app, _ = e.st.GetAppBySlug("hris")
	if app.Active {
		t.Fatal("active should be false when checkbox omitted")
	}

	// Slug change before releases is allowed.
	rec = e.postForm("/admin/apps/hris/edit", url.Values{
		"_csrf": {csrf}, "name": {"HRIS Baru"}, "slug": {"hris-v2"}, "description": {"desc baru"}, "active": {"1"},
	}, c)
	if rec.Code != 303 || rec.Header().Get("Location") != "/admin/apps/hris-v2" {
		t.Fatalf("slug change status=%d location=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}

	// With a release, slug change is rejected.
	app, _ = e.st.GetAppBySlug("hris-v2")
	if _, err := e.svc.SaveRelease(app, "windows", "1.0.0", "", "app.exe", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	rec = e.postForm("/admin/apps/hris-v2/edit", url.Values{
		"_csrf": {csrf}, "name": {"Nama Diubah"}, "slug": {"hris-lain"}, "description": {"x"}, "active": {"1"},
	}, c)
	if rec.Code != 400 {
		t.Fatalf("locked slug status = %d, want 400", rec.Code)
	}
	got, err := e.st.GetAppBySlug("hris-v2")
	if err != nil || got.Slug != "hris-v2" || got.Name != "HRIS Baru" {
		t.Fatalf("locked slug must not change anything: %+v, %v", got, err)
	}

	// Rotate key.
	oldKey := got.APIKey
	rec = e.postForm("/admin/apps/hris-v2/rotate-key", url.Values{"_csrf": {csrf}}, c)
	if rec.Code != 303 {
		t.Fatalf("rotate-key status = %d", rec.Code)
	}
	got, _ = e.st.GetAppBySlug("hris-v2")
	if got.APIKey == oldKey || !strings.HasPrefix(got.APIKey, "upd_") {
		t.Fatalf("key not rotated: %q -> %q", oldKey, got.APIKey)
	}
}

func TestAdminPostRejectsBadCSRF(t *testing.T) {
	e := newTestEnv(t)
	c, _ := e.login(t)
	before, _ := e.st.ListApps()
	rec := e.postForm("/admin/apps", url.Values{"_csrf": {"salah"}, "name": {"Evil"}, "slug": {"evil"}}, c)
	if rec.Code != 403 {
		t.Fatalf("bad csrf status = %d, want 403", rec.Code)
	}
	after, _ := e.st.ListApps()
	if len(after) != len(before) {
		t.Fatal("bad csrf created an app")
	}
}

func TestDetailShowsAPIKeyAndUrls(t *testing.T) {
	e := newTestEnv(t)
	c, _ := e.login(t)
	rec := e.getWithCookie("/admin/apps/hris", c)
	if rec.Code != 200 {
		t.Fatalf("detail status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"upd_valid",
		"/api/v1/apps/hris/windows/latest",
		`enctype="multipart/form-data"`,
		`name="file"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("detail page missing %q", want)
		}
	}
	// goroutine check: release list empty state still renders
	if rec := e.getWithCookie("/admin/apps/missing", c); rec.Code != 404 {
		t.Fatalf("missing app detail status = %d, want 404", rec.Code)
	}
	_ = store.App{}
}

func TestEditAppDuplicateSlugDoesNotRetargetOtherApp(t *testing.T) {
	e := newTestEnv(t)
	other := &store.App{Slug: "other", Name: "Other", APIKey: "upd_other", Active: true}
	if err := e.st.CreateApp(other); err != nil {
		t.Fatal(err)
	}
	c, csrf := e.login(t)
	rec := e.postForm("/admin/apps/hris/edit", url.Values{
		"_csrf": {csrf}, "name": {"HRIS"}, "slug": {"other"}, "description": {"x"}, "active": {"1"},
	}, c)
	if rec.Code != 400 {
		t.Fatalf("duplicate slug edit status = %d, want 400", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, `action="/admin/apps/other/`) {
		t.Fatalf("error page renders form actions targeting the other app")
	}
	if !strings.Contains(body, `action="/admin/apps/hris/edit"`) {
		t.Fatalf("error page should keep form actions targeting hris")
	}
	got, _ := e.st.GetAppBySlug("other")
	if got.Name != "Other" || got.APIKey != "upd_other" {
		t.Fatalf("other app mutated: %+v", got)
	}
	hris, _ := e.st.GetAppBySlug("hris")
	if hris.Slug != "hris" || hris.Name != "HRIS" {
		t.Fatalf("hris unexpectedly changed: %+v", hris)
	}
}
