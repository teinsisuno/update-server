package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"net/http"

	"updateserver/internal/auth"
	"updateserver/internal/config"
	"updateserver/internal/store"
	"updateserver/internal/update"
	"updateserver/web"
)

type Server struct {
	Store    *store.Store
	Service  *update.Service
	Config   *config.Config
	Sessions *auth.Sessions

	templates *template.Template
	mux       *http.ServeMux
}

func New(st *store.Store, svc *update.Service, cfg *config.Config, sessions *auth.Sessions) (*Server, error) {
	tmpl, err := template.ParseFS(web.FS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	s := &Server{
		Store:     st,
		Service:   svc,
		Config:    cfg,
		Sessions:  sessions,
		templates: tmpl,
		mux:       http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /api/v1/apps/{slug}/{platform}/latest", s.handleLatest)
	s.mux.HandleFunc("GET /api/v1/apps/{slug}/{platform}/download/{version}", s.handleDownload)
	s.mux.HandleFunc("GET /web/{slug}/{path...}", s.handleWeb)

	s.mux.HandleFunc("GET /admin/login", s.handleLoginGet)
	s.mux.HandleFunc("POST /admin/login", s.handleLoginPost)
	s.mux.HandleFunc("POST /admin/logout", s.handleLogout)
	s.mux.HandleFunc("GET /admin/{$}", s.requireAdmin(s.handleAppsList))
	s.mux.HandleFunc("GET /admin/apps/new", s.requireAdmin(s.handleNewAppGet))
	s.mux.HandleFunc("POST /admin/apps", s.requireAdmin(s.handleCreateApp))
	s.mux.HandleFunc("GET /admin/apps/{slug}", s.requireAdmin(s.handleAppDetail))
	s.mux.HandleFunc("POST /admin/apps/{slug}/edit", s.requireAdmin(s.handleEditApp))
	s.mux.HandleFunc("POST /admin/apps/{slug}/rotate-key", s.requireAdmin(s.handleRotateKey))
	s.mux.HandleFunc("POST /admin/apps/{slug}/releases", s.requireAdmin(s.handleUploadRelease))
	s.mux.HandleFunc("POST /admin/apps/{slug}/releases/{id}/latest", s.requireAdmin(s.handleSetLatestRelease))
	s.mux.HandleFunc("POST /admin/apps/{slug}/releases/{id}/delete", s.requireAdmin(s.handleDeleteRelease))
	s.mux.HandleFunc("GET /admin/apps/{slug}/releases/{id}/download", s.requireAdmin(s.handleAdminReleaseDownload))

	sub, err := fs.Sub(web.FS, "static")
	if err != nil {
		return nil, err
	}
	s.mux.Handle("GET /admin/static/", http.StripPrefix("/admin/static/", http.FileServer(http.FS(sub))))
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) authorizeApp(r *http.Request, app *store.App) bool {
	if app.Public {
		return true
	}
	key := r.Header.Get("X-API-Key")
	if key == "" {
		key = r.URL.Query().Get("key")
	}
	if key == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(key), []byte(app.APIKey)) == 1
}

func (s *Server) loadActiveApp(w http.ResponseWriter, r *http.Request) (*store.App, bool) {
	app, err := s.Store.GetAppBySlug(r.PathValue("slug"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !app.Active) {
		writeError(w, http.StatusNotFound, "not found")
		return nil, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return nil, false
	}
	return app, true
}
