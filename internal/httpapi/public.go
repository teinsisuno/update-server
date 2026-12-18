package httpapi

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"updateserver/internal/store"
	"updateserver/internal/update"
)

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleLatest(w http.ResponseWriter, r *http.Request) {
	app, ok := s.loadActiveApp(w, r)
	if !ok {
		return
	}
	if !s.authorizeApp(r, app) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	platform := r.PathValue("platform")
	res, err := s.Service.Latest(app, platform, r.URL.Query().Get("current"))
	switch {
	case errors.Is(err, update.ErrBadPlatform):
		writeError(w, http.StatusBadRequest, "invalid platform")
		return
	case errors.Is(err, update.ErrBadVersion):
		writeError(w, http.StatusBadRequest, "invalid version")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	app, ok := s.loadActiveApp(w, r)
	if !ok {
		return
	}
	if !s.authorizeApp(r, app) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	platform := r.PathValue("platform")
	version := r.PathValue("version")
	rel, err := s.Store.GetRelease(app.ID, platform, version)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	f, err := os.Open(s.Service.FilePath(app.Slug, rel))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	defer f.Close()
	if disp := mime.FormatMediaType("attachment", map[string]string{"filename": rel.Filename}); disp != "" {
		w.Header().Set("Content-Disposition", disp)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, rel.Filename, rel.CreatedAt, f)
}

func (s *Server) handleWeb(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	app, err := s.Store.GetAppBySlug(slug)
	if err != nil || !app.Active {
		http.NotFound(w, r)
		return
	}
	webDir := s.Service.WebDir(slug)
	rel := r.PathValue("path")
	cleaned := path.Clean("/" + rel)
	if rel == "" || strings.HasSuffix(rel, "/") || cleaned == "/" {
		cleaned = path.Join(cleaned, "index.html")
	}
	target := filepath.Join(webDir, filepath.FromSlash(strings.TrimPrefix(cleaned, "/")))
	if target != webDir && !strings.HasPrefix(target, webDir+string(filepath.Separator)) {
		http.NotFound(w, r)
		return
	}
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		target = filepath.Join(target, "index.html")
	}
	if _, err := os.Stat(target); err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, target)
}
