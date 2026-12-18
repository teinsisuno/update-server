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
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

type webStage struct {
	targetDir string
	tmpDir    string
}

// stageWeb validates and extracts a web release zip into a temporary
// directory without touching the live build. Invalid zip entries (path
// traversal, absolute paths, backslashes, drive letters) return ErrBadFile.
func stageWeb(dataDir, appSlug, zipPath, version string, publishedAt time.Time) (*webStage, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, ErrBadFile
	}
	defer zr.Close()

	webRoot := filepath.Join(dataDir, "web")
	if err := os.MkdirAll(webRoot, 0o755); err != nil {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp(webRoot, ".extract-")
	if err != nil {
		return nil, err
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
			return nil, ErrBadFile
		}
		cleaned := path.Clean(name)
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return nil, ErrBadFile
		}
		target := filepath.Join(tmpDir, filepath.FromSlash(cleaned))
		if target != tmpDir && !strings.HasPrefix(target, tmpDir+string(filepath.Separator)) {
			return nil, ErrBadFile
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return nil, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		in, err := f.Open()
		if err != nil {
			return nil, ErrBadFile
		}
		out, err := os.Create(target)
		if err != nil {
			in.Close()
			return nil, err
		}
		_, copyErr := io.Copy(out, in)
		in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}

	meta := struct {
		Version     string `json:"version"`
		PublishedAt string `json:"published_at"`
	}{Version: version, PublishedAt: publishedAt.UTC().Format(time.RFC3339)}
	data, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "version.json"), data, 0o644); err != nil {
		return nil, err
	}

	cleanup = false
	return &webStage{targetDir: filepath.Join(webRoot, appSlug), tmpDir: tmpDir}, nil
}

func (st *webStage) discard() {
	if st != nil && st.tmpDir != "" {
		os.RemoveAll(st.tmpDir)
		st.tmpDir = ""
	}
}

// commit swaps the staged build into place. On failure the previous build is
// restored and the staged directory is left for discard().
func (st *webStage) commit() error {
	oldDir := st.targetDir + ".old-" + randomSuffix()
	hadOld := false
	if _, err := os.Stat(st.targetDir); err == nil {
		if err := os.Rename(st.targetDir, oldDir); err != nil {
			return fmt.Errorf("swap web build: %w", err)
		}
		hadOld = true
	}
	if err := os.Rename(st.tmpDir, st.targetDir); err != nil {
		if hadOld {
			os.Rename(oldDir, st.targetDir)
		}
		return fmt.Errorf("swap web build: %w", err)
	}
	st.tmpDir = ""
	if hadOld {
		os.RemoveAll(oldDir)
	}
	return nil
}

func extractWeb(dataDir, appSlug, zipPath, version string, publishedAt time.Time) error {
	st, err := stageWeb(dataDir, appSlug, zipPath, version, publishedAt)
	if err != nil {
		return err
	}
	defer st.discard()
	return st.commit()
}
