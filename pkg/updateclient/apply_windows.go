//go:build windows

package updateclient

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func quoteArg(a string) string {
	return `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
}

func buildUpdateScript(pid int, exePath, newPath string, args []string) string {
	var b strings.Builder
	b.WriteString("@echo off\r\n")
	b.WriteString("setlocal\r\n")
	b.WriteString(":wait\r\n")
	fmt.Fprintf(&b, "tasklist /FI \"PID eq %d\" 2>nul | find \"%d\" >nul\r\n", pid, pid)
	b.WriteString("if errorlevel 1 goto replace\r\n")
	b.WriteString("timeout /t 1 /nobreak >nul\r\n")
	b.WriteString("goto wait\r\n")
	b.WriteString(":replace\r\n")
	fmt.Fprintf(&b, "move /Y %s %s\r\n", quoteArg(newPath), quoteArg(exePath))
	parts := []string{`start ""`, quoteArg(exePath)}
	for _, a := range args {
		parts = append(parts, quoteArg(a))
	}
	b.WriteString(strings.Join(parts, " ") + "\r\n")
	b.WriteString("del \"%~f0\"\r\n")
	return b.String()
}

func ApplyAndRestart(opts ApplyOptions) error {
	if opts.ExecutablePath == "" || opts.NewBinaryPath == "" {
		return errors.New("ExecutablePath and NewBinaryPath are required")
	}
	script := buildUpdateScript(os.Getpid(), opts.ExecutablePath, opts.NewBinaryPath, opts.ExtraArgs)
	f, err := os.CreateTemp(os.TempDir(), "updateserver-restart-"+strconv.Itoa(os.Getpid())+"-*.bat")
	if err != nil {
		return err
	}
	path := f.Name()
	if _, err := f.WriteString(script); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return err
	}
	cmd := exec.Command("cmd", "/C", "start", "", "/B", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008} // DETACHED_PROCESS
	if err := cmd.Start(); err != nil {
		os.Remove(path)
		return err
	}
	os.Exit(0)
	return nil
}
