package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestLoadCreatesDefaultsAndPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")

	cfg, pw, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenAddr != DefaultListenAddr || cfg.DataDir != DefaultDataDir ||
		cfg.MaxUploadMB != DefaultMaxUploadMB || cfg.AdminUser != DefaultAdminUser ||
		cfg.SessionHours != DefaultSessionHours {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if pw == "" {
		t.Fatal("expected generated password")
	}
	if cfg.AdminPasswordHash == pw || strings.Contains(cfg.AdminPasswordHash, pw) {
		t.Fatal("password hash must not be plaintext")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(cfg.AdminPasswordHash), []byte(pw)); err != nil {
		t.Fatalf("generated password does not match hash: %v", err)
	}
	if len(cfg.SessionSecret) != 64 {
		t.Fatalf("session secret length = %d, want 64", len(cfg.SessionSecret))
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file not written: %v", err)
	}
}

func TestLoadPreservesExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	cfg1, pw1, err := Load(path)
	if err != nil {
		t.Fatalf("first Load: %v", err)
	}
	if pw1 == "" {
		t.Fatal("expected password on first load")
	}
	cfg2, pw2, err := Load(path)
	if err != nil {
		t.Fatalf("second Load: %v", err)
	}
	if pw2 != "" {
		t.Fatal("expected no generated password on second load")
	}
	if cfg2.AdminPasswordHash != cfg1.AdminPasswordHash || cfg2.SessionSecret != cfg1.SessionSecret {
		t.Fatal("hash/secret changed between loads")
	}
}

func TestLoadRejectsInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(path); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}
