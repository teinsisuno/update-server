package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"updateserver/internal/auth"
	"updateserver/internal/config"
	"updateserver/internal/httpapi"
	"updateserver/internal/store"
	"updateserver/internal/update"
)

func main() {
	cfgPath := flag.String("config", "config.json", "path to config file")
	listen := flag.String("listen", "", "override listen_addr")
	dataDir := flag.String("data", "", "override data_dir")
	flag.Parse()

	cfg, genPw, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	if *listen != "" {
		cfg.ListenAddr = *listen
	}
	if *dataDir != "" {
		cfg.DataDir = *dataDir
	}

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "update.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	svc := &update.Service{
		Store:          st,
		DataDir:        cfg.DataDir,
		MaxUploadBytes: int64(cfg.MaxUploadMB) << 20,
	}
	sessions := auth.NewSessions([]byte(cfg.SessionSecret), time.Duration(cfg.SessionHours)*time.Hour)
	srv, err := httpapi.New(st, svc, cfg, sessions)
	if err != nil {
		log.Fatal(err)
	}

	log.Printf("update server listening on http://%s", cfg.ListenAddr)
	log.Printf("admin panel: http://%s/admin  (user: %s)", cfg.ListenAddr, cfg.AdminUser)
	if genPw != "" {
		log.Printf("GENERATED ADMIN PASSWORD (catat sekarang): %s", genPw)
	}
	if err := http.ListenAndServe(cfg.ListenAddr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}
