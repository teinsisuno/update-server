package update

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

func randomSuffix() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// extractWeb extracts a web release zip into data/web/<slug>/ atomically.
// Invalid zip entries (path traversal, absolute paths, backslashes, drive
// letters) return ErrBadFile and leave the existing build untouched.
func extractWeb(dataDir, appSlug, zipPath, version string, publishedAt time.Time) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return ErrBadFile
	}
	defer zr.Close()

	webRoot := filepath.Join(dataDir, "web")
	if err := os.MkdirAll(webRoot, 0o755); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp(webRoot, ".extract-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(tmpDir)
		}
	}()

	for _, f := range zr.File {
		name := f.Name
		if name == "" || strings.ContainsAny(name, "\\:") || strings.HasPrefix(name, "/") {
			return ErrBadFile
		}
		cleaned := path.Clean(name)
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return ErrBadFile
		}
		target := filepath.Join(tmpDir, filepath.FromSlash(cleaned))
		if target != tmpDir && !strings.HasPrefix(target, tmpDir+string(filepath.Separator)) {
			return ErrBadFile
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return ErrBadFile
		}
		out, err := os.Create(target)
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}

	meta := struct {
		Version     string `json:"version"`
		PublishedAt string `json:"published_at"`
	}{Version: version, PublishedAt: publishedAt.UTC().Format(time.RFC3339)}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "version.json"), data, 0o644); err != nil {
		return err
	}

	targetDir := filepath.Join(webRoot, appSlug)
	oldDir := targetDir + ".old-" + randomSuffix()
	hadOld := false
	if _, err := os.Stat(targetDir); err == nil {
		if err := os.Rename(targetDir, oldDir); err != nil {
			return fmt.Errorf("swap web build: %w", err)
		}
		hadOld = true
	}
	if err := os.Rename(tmpDir, targetDir); err != nil {
		if hadOld {
			os.Rename(oldDir, targetDir)
		}
		return fmt.Errorf("swap web build: %w", err)
	}
	cleanup = false
	if hadOld {
		os.RemoveAll(oldDir)
	}
	return nil
}
