//go:build !windows

package updateclient

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func ApplyAndRestart(opts ApplyOptions) error {
	if opts.ExecutablePath == "" || opts.NewBinaryPath == "" {
		return errors.New("ExecutablePath and NewBinaryPath are required")
	}
	data, err := os.ReadFile(opts.NewBinaryPath)
	if err != nil {
		return err
	}
	dir := filepath.Dir(opts.ExecutablePath)
	tmp, err := os.CreateTemp(dir, ".update-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, opts.ExecutablePath); err != nil {
		return err
	}
	cleanup = false
	args := append([]string{opts.ExecutablePath}, opts.ExtraArgs...)
	return syscall.Exec(opts.ExecutablePath, args, os.Environ())
}
