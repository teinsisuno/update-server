//go:build windows

package updateclient

import (
	"strings"
	"testing"
)

func TestBuildUpdateScript(t *testing.T) {
	script := buildUpdateScript(1234, `C:\app\app.exe`, `C:\tmp\new.exe`, []string{"--flag", "value"})
	for _, want := range []string{
		`move /Y "C:\tmp\new.exe" "C:\app\app.exe"`,
		`start "" "C:\app\app.exe" "--flag" "value"`,
		"PID eq 1234",
		"del ",
		":wait",
		":replace",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q:\n%s", want, script)
		}
	}
}
