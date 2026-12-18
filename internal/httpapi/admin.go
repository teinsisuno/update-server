package httpapi

import (
	"crypto/subtle"
	"errors"
	"log"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"updateserver/internal/auth"
	"updateserver/internal/store"
	"updateserver/internal/update"
)

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,48}$`)

var platforms = []string{"windows", "linux", "android", "web"}

type pageData struct {
	Title string
	CSRF  string
	Msg   string
	Err   string
}

type loginData struct {
	pageData
	User string
}

type appsData struct {
	pageData
	Apps []store.App
}

type appFormData struct {
	pageData
	Name        string
	Slug        string
	Description string
}

type detailData struct {
	pageData
	App         *store.App
	Releases    []store.Release
	Latest      map[string]*store.Release
	HasReleases bool
	Platforms   []string
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.templates.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

func (s *Server) isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   s.Config.SessionHours * 3600,
		Secure:   s.isHTTPS(r),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Secure:   s.isHTTPS(r),
	})
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(auth.SessionCookieName)
		if err != nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		if _, ok := s.Sessions.Verify(c.Value); !ok {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

func (s *Server) csrfFor(r *http.Request) string {
	c, err := r.Cookie(auth.SessionCookieName)
	if err != nil {
		return ""
	}
	return s.Sessions.CSRF(c.Value)
}

func (s *Server) checkCSRF(r *http.Request) bool {
	c, err := r.Cookie(auth.SessionCookieName)
	if err != nil {
		return false
	}
	got := r.FormValue("_csrf")
	want := s.Sessions.CSRF(c.Value)
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 49 {
		out = strings.Trim(out[:49], "-")
	}
	return out
}

func (s *Server) handleLoginGet(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "login.html", loginData{pageData: pageData{Title: "Masuk"}})
}

func (s *Server) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	user := r.FormValue("user")
	pass := r.FormValue("password")
	if user != s.Config.AdminUser || !auth.CheckPassword(s.Config.AdminPasswordHash, pass) {
		s.render(w, http.StatusUnauthorized, "login.html", loginData{
			pageData: pageData{Title: "Masuk", Err: "Username atau password salah"},
			User:     user,
		})
		return
	}
	s.setSessionCookie(w, r, s.Sessions.New(user))
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	s.clearSessionCookie(w, r)
	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

func (s *Server) handleAppsList(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Store.ListApps()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.render(w, http.StatusOK, "apps.html", appsData{
		pageData: pageData{Title: "Aplikasi", CSRF: s.csrfFor(r), Msg: r.URL.Query().Get("msg")},
		Apps:     apps,
	})
}

func (s *Server) handleNewAppGet(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "app_new.html", appFormData{
		pageData: pageData{Title: "Tambah Aplikasi", CSRF: s.csrfFor(r)},
	})
}

func (s *Server) handleCreateApp(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	slug := strings.TrimSpace(r.FormValue("slug"))
	if slug == "" {
		slug = slugify(name)
	}
	desc := strings.TrimSpace(r.FormValue("description"))
	form := appFormData{
		pageData:    pageData{Title: "Tambah Aplikasi", CSRF: s.csrfFor(r)},
		Name:        name,
		Slug:        r.FormValue("slug"),
		Description: desc,
	}
	if name == "" || !slugRe.MatchString(slug) {
		form.Err = "Nama wajib diisi dan slug harus huruf kecil, angka, atau tanda hubung."
		s.render(w, http.StatusBadRequest, "app_new.html", form)
		return
	}
	key, err := auth.GenerateAPIKey()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	app := &store.App{Slug: slug, Name: name, Description: desc, APIKey: key, Active: true, Public: false}
	if err := s.Store.CreateApp(app); err != nil {
		if errors.Is(err, store.ErrConflict) {
			form.Err = "Slug sudah dipakai aplikasi lain."
			s.render(w, http.StatusBadRequest, "app_new.html", form)
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/apps/"+app.Slug, http.StatusSeeOther)
}

func (s *Server) renderDetail(w http.ResponseWriter, status int, r *http.Request, app *store.App, msg, errMsg string) {
	releases, err := s.Store.ListReleases(app.ID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	latest := map[string]*store.Release{}
	for i := range releases {
		if releases[i].IsLatest {
			rel := releases[i]
			latest[rel.Platform] = &rel
		}
	}
	hasReleases := len(releases) > 0
	s.render(w, status, "app_detail.html", detailData{
		pageData:    pageData{Title: app.Name, CSRF: s.csrfFor(r), Msg: msg, Err: errMsg},
		App:         app,
		Releases:    releases,
		Latest:      latest,
		HasReleases: hasReleases,
		Platforms:   platforms,
	})
}

func (s *Server) loadApp(w http.ResponseWriter, r *http.Request) (*store.App, bool) {
	app, err := s.Store.GetAppBySlug(r.PathValue("slug"))
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return nil, false
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil, false
	}
	return app, true
}

func (s *Server) handleAppDetail(w http.ResponseWriter, r *http.Request) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	s.renderDetail(w, http.StatusOK, r, app, r.URL.Query().Get("msg"), "")
}

func (s *Server) handleEditApp(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	slug := strings.TrimSpace(r.FormValue("slug"))
	desc := strings.TrimSpace(r.FormValue("description"))
	active := r.FormValue("active") != ""
	public := r.FormValue("public") != ""

	if name == "" || !slugRe.MatchString(slug) {
		s.renderDetail(w, http.StatusBadRequest, r, app, "", "Nama wajib diisi dan slug harus huruf kecil, angka, atau tanda hubung.")
		return
	}
	if slug != app.Slug {
		has, err := s.Store.HasReleases(app.ID)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if has {
			s.renderDetail(w, http.StatusBadRequest, r, app, "", "Slug terkunci karena aplikasi sudah punya rilis.")
			return
		}
	}
	updated := *app
	updated.Name = name
	updated.Slug = slug
	updated.Description = desc
	updated.Active = active
	updated.Public = public
	if err := s.Store.UpdateApp(&updated); err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.renderDetail(w, http.StatusBadRequest, r, app, "", "Slug sudah dipakai aplikasi lain.")
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/apps/"+updated.Slug, http.StatusSeeOther)
}

func (s *Server) handleUploadRelease(w http.ResponseWriter, r *http.Request) {
	limit := s.Service.MaxUploadBytes + 2<<20
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "file too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	platform := r.FormValue("platform")
	version := strings.TrimSpace(r.FormValue("version"))
	notes := r.FormValue("notes")
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid file")
		return
	}
	defer file.Close()
	if s.Service.MaxUploadBytes > 0 && header.Size > s.Service.MaxUploadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file too large")
		return
	}
	_, err = s.Service.SaveRelease(app, platform, version, notes, header.Filename, file)
	switch {
	case err == nil:
		http.Redirect(w, r, "/admin/apps/"+app.Slug, http.StatusSeeOther)
	case errors.Is(err, update.ErrBadPlatform):
		writeError(w, http.StatusBadRequest, "invalid platform")
	case errors.Is(err, update.ErrBadVersion):
		writeError(w, http.StatusBadRequest, "invalid version")
	case errors.Is(err, update.ErrBadFile):
		writeError(w, http.StatusBadRequest, "invalid file")
	case errors.Is(err, update.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "file too large")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "version already exists")
	default:
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func (s *Server) handleSetLatestRelease(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.Service.SetLatest(app, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/apps/"+app.Slug, http.StatusSeeOther)
}

func (s *Server) handleDeleteRelease(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.Service.DeleteRelease(app, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/apps/"+app.Slug, http.StatusSeeOther)
}

func (s *Server) handleAdminReleaseDownload(w http.ResponseWriter, r *http.Request) {
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rel, err := s.Store.GetReleaseByID(id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && rel.AppID != app.ID) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	f, err := os.Open(s.Service.FilePath(app.Slug, rel))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if disp := mime.FormatMediaType("attachment", map[string]string{"filename": rel.Filename}); disp != "" {
		w.Header().Set("Content-Disposition", disp)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, rel.Filename, rel.CreatedAt, f)
}

func (s *Server) handleRotateKey(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.checkCSRF(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	app, ok := s.loadApp(w, r)
	if !ok {
		return
	}
	key, err := auth.GenerateAPIKey()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	app.APIKey = key
	if err := s.Store.UpdateApp(app); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/apps/"+app.Slug, http.StatusSeeOther)
}
