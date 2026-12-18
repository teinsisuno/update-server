package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"

	"golang.org/x/crypto/bcrypt"
)

const (
	DefaultListenAddr   = "127.0.0.1:5454"
	DefaultDataDir      = "./data"
	DefaultMaxUploadMB  = 2048
	DefaultAdminUser    = "admin"
	DefaultSessionHours = 24
)

type Config struct {
	ListenAddr        string `json:"listen_addr"`
	DataDir           string `json:"data_dir"`
	MaxUploadMB       int    `json:"max_upload_mb"`
	AdminUser         string `json:"admin_user"`
	AdminPasswordHash string `json:"admin_password_hash"`
	SessionSecret     string `json:"session_secret"`
	SessionHours      int    `json:"session_hours"`
}

// Load reads the config file at path (creating it with defaults if missing),
// fills in generated secrets, and returns the config. generatedPassword is
// non-empty only when a new admin password was generated during this call.
func Load(path string) (cfg *Config, generatedPassword string, err error) {
	cfg = &Config{
		ListenAddr:   DefaultListenAddr,
		DataDir:      DefaultDataDir,
		MaxUploadMB:  DefaultMaxUploadMB,
		AdminUser:    DefaultAdminUser,
		SessionHours: DefaultSessionHours,
	}

	raw, readErr := os.ReadFile(path)
	existed := true
	if readErr != nil {
		if !errors.Is(readErr, os.ErrNotExist) {
			return nil, "", fmt.Errorf("read config: %w", readErr)
		}
		existed = false
	}
	if existed {
		if err := json.Unmarshal(raw, cfg); err != nil {
			return nil, "", fmt.Errorf("parse config: %w", err)
		}
		applyDefaults(cfg)
	}

	changed := !existed
	if cfg.AdminPasswordHash == "" {
		pw, err := randomString(16)
		if err != nil {
			return nil, "", err
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
		if err != nil {
			return nil, "", fmt.Errorf("hash password: %w", err)
		}
		cfg.AdminPasswordHash = string(hash)
		generatedPassword = pw
		changed = true
	}
	if cfg.SessionSecret == "" {
		secret, err := randomHex(32)
		if err != nil {
			return nil, "", err
		}
		cfg.SessionSecret = secret
		changed = true
	}

	if changed {
		if err := save(path, cfg); err != nil {
			return nil, "", err
		}
	}
	return cfg, generatedPassword, nil
}

func applyDefaults(cfg *Config) {
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = DefaultListenAddr
	}
	if cfg.DataDir == "" {
		cfg.DataDir = DefaultDataDir
	}
	if cfg.MaxUploadMB <= 0 {
		cfg.MaxUploadMB = DefaultMaxUploadMB
	}
	if cfg.AdminUser == "" {
		cfg.AdminUser = DefaultAdminUser
	}
	if cfg.SessionHours <= 0 {
		cfg.SessionHours = DefaultSessionHours
	}
}

func save(path string, cfg *Config) error {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create config dir: %w", err)
		}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

const alnum = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

func randomString(n int) (string, error) {
	out := make([]byte, n)
	max := big.NewInt(int64(len(alnum)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = alnum[v.Int64()]
	}
	return string(out), nil
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
