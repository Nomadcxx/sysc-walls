package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// clientBin is built once for the whole package: handleSetCommand calls
// os.Exit, so the CLI has to run as a subprocess, and rebuilding per test
// dominates the runtime otherwise.
var clientBin string

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("go"); err != nil {
		clientBin = ""
		os.Exit(m.Run())
	}

	dir, err := os.MkdirTemp("", "sysc-walls-client-bin")
	if err != nil {
		panic(err)
	}
	clientBin = filepath.Join(dir, "client")

	// These tests exercise CLI behavior, not checkout VCS metadata.
	build := exec.Command("go", "build", "-buildvcs=false", "-o", clientBin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		panic("building client: " + err.Error() + "\n" + string(out))
	}

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// runClient invokes the client binary as a subprocess so the real exit status
// and output can be asserted.
func runClient(t *testing.T, home string, args ...string) (stdout string, code int) {
	t.Helper()

	if clientBin == "" {
		t.Skip("go toolchain not available")
	}

	cmd := exec.Command(clientBin, args...)
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out

	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return out.String(), ee.ExitCode()
		}
		t.Fatalf("running client: %v", err)
	}
	return out.String(), 0
}

func readEffect(t *testing.T, home string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".config", "sysc-walls", "daemon.conf"))
	if err != nil {
		t.Fatalf("reading config: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "effect") {
			if i := strings.Index(line, "="); i >= 0 {
				return strings.TrimSpace(line[i+1:])
			}
		}
	}
	return ""
}

func readConfigValue(t *testing.T, home, key string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".config", "sysc-walls", "daemon.conf"))
	if err != nil {
		t.Fatalf("reading config: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(name) == key {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// TestSetRejectsUnknownEffect covers #52: an invalid effect was accepted
// silently, reported as a success, and left the stored value untouched.
func TestSetRejectsUnknownEffect(t *testing.T) {
	home := t.TempDir()

	// Seed a known-good value.
	if out, code := runClient(t, home, "set", "effect", "matrix"); code != 0 {
		t.Fatalf("seeding effect failed (code %d): %s", code, out)
	}

	out, code := runClient(t, home, "set", "effect", "not-a-real-effect")

	if code == 0 {
		t.Errorf("set with an invalid effect exited 0, want non-zero; output: %s", out)
	}
	if strings.Contains(out, "Set animation effect to:") {
		t.Errorf("set reported success for a rejected value; output: %s", out)
	}
	if got := readEffect(t, home); got != "matrix" {
		t.Errorf("stored effect = %q, want %q — a rejected value must not be written", got, "matrix")
	}
}

// TestSetRejectsUnknownTheme is the same case for themes.
func TestSetRejectsUnknownTheme(t *testing.T) {
	home := t.TempDir()

	if out, code := runClient(t, home, "set", "theme", "rama"); code != 0 {
		t.Fatalf("seeding theme failed (code %d): %s", code, out)
	}

	out, code := runClient(t, home, "set", "theme", "not-a-real-theme")

	if code == 0 {
		t.Errorf("set with an invalid theme exited 0, want non-zero; output: %s", out)
	}
	if strings.Contains(out, "Set animation theme to:") {
		t.Errorf("set reported success for a rejected value; output: %s", out)
	}
}

// TestSetAcceptsValidValues guards the fix from over-correcting: valid values
// must still succeed and still be written.
func TestSetAcceptsValidValues(t *testing.T) {
	home := t.TempDir()

	out, code := runClient(t, home, "set", "effect", "fireworks")
	if code != 0 {
		t.Fatalf("set effect fireworks failed (code %d): %s", code, out)
	}
	if !strings.Contains(out, "Set animation effect to: fireworks") {
		t.Errorf("expected a success message, got: %s", out)
	}
	if got := readEffect(t, home); got != "fireworks" {
		t.Errorf("stored effect = %q, want %q", got, "fireworks")
	}

	out, code = runClient(t, home, "set", "timeout", "7m")
	if code != 0 {
		t.Fatalf("set timeout 7m failed (code %d): %s", code, out)
	}
}

func TestSetThemeDisablesShellFollowingAndCanReenable(t *testing.T) {
	home := t.TempDir()
	if out, code := runClient(t, home, "set", "theme", "nord"); code != 0 {
		t.Fatalf("set theme failed (code %d): %s", code, out)
	}
	if got := readConfigValue(t, home, "follow_shell"); got != "false" {
		t.Fatalf("follow_shell after manual theme = %q, want false", got)
	}
	out, code := runClient(t, home, "set", "follow-shell", "true")
	if code != 0 {
		t.Fatalf("re-enable shell theme following failed (code %d): %s", code, out)
	}
	if got := readConfigValue(t, home, "follow_shell"); got != "true" {
		t.Fatalf("follow_shell after re-enable = %q, want true", got)
	}
}

// TestSetFailsWhenConfigCannotBeWritten covers the second half of #52: a
// failed save used to be a warning with exit 0.
func TestSetFailsWhenConfigCannotBeWritten(t *testing.T) {
	home := t.TempDir()

	// A regular file where the config directory needs to be makes MkdirAll fail.
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatalf("preparing home: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config"), []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("blocking .config: %v", err)
	}

	out, code := runClient(t, home, "set", "effect", "matrix")
	if code == 0 {
		t.Errorf("set exited 0 despite being unable to write the config; output: %s", out)
	}
	if strings.Contains(out, "Set animation effect to:") {
		t.Errorf("set reported success although the write failed; output: %s", out)
	}
}

func TestSetSavesEverySettingInOneCall(t *testing.T) {
	home := t.TempDir()
	art := filepath.Join(home, ".config", "my art.txt")
	if err := os.MkdirAll(filepath.Dir(art), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(art, []byte("art"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runClient(t, home, "set", "effect", "fire", "theme", "nord", "timeout", "7m",
		"file", art, "datetime", "true", "datetime-position", "top")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	want := map[string]string{"effect": "fire", "theme": "nord", "timeout": "7m", "file": art, "datetime": "true", "position": "top"}
	for key, value := range want {
		if got := readConfigValue(t, home, key); got != value {
			t.Errorf("%s = %q, want %q", key, got, value)
		}
	}
	// A later change keeps the artwork, and an empty path clears it.
	if out, code := runClient(t, home, "set", "effect", "rain"); code != 0 || readConfigValue(t, home, "file") != art {
		t.Errorf("artwork lost by another change (exit %d): %s", code, out)
	}
	if out, code := runClient(t, home, "set", "file", ""); code != 0 || readConfigValue(t, home, "file") != "" {
		t.Errorf("artwork not cleared (exit %d): %s", code, out)
	}
}

func TestSetSavesNothingWhenOneSettingIsRefused(t *testing.T) {
	home := t.TempDir()
	if out, code := runClient(t, home, "set", "effect", "matrix"); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for name, refused := range map[string][]string{
		"unknown key":       {"nope", "1"},
		"missing value":     {"theme"},
		"key given twice":   {"effect", "rain"},
		"bad boolean":       {"datetime", "maybe"},
		"bad position":      {"datetime-position", "left"},
		"missing artwork":   {"file", filepath.Join(home, ".config", "missing.txt")},
		"artwork elsewhere": {"file", "/etc/hostname"},
		"artwork directory": {"file", filepath.Join(home, ".config")},
		"injected line":     {"file", filepath.Join(home, ".config", "a") + "\ntheme = nord"},
	} {
		out, code := runClient(t, home, append([]string{"set", "effect", "fire"}, refused...)...)
		if code == 0 || strings.Contains(out, "Set animation effect to:") {
			t.Errorf("%s: exit %d, output %q", name, code, out)
		}
		if got := readEffect(t, home); got != "matrix" {
			t.Errorf("%s: effect became %q", name, got)
		}
	}
}

func TestSetKeepsAConfigItCannotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	home := t.TempDir()
	path := filepath.Join(home, ".config", "sysc-walls", "daemon.conf")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[idle]\ntimeout = 42m\n"), 0); err != nil {
		t.Fatal(err)
	}
	if out, code := runClient(t, home, "set", "effect", "fire"); code == 0 {
		t.Errorf("reported success over an unreadable config: %s", out)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readConfigValue(t, home, "timeout"); got != "42m" {
		t.Errorf("timeout = %q, the unreadable config was replaced", got)
	}
}

func TestSetTerminalKeysStandAlone(t *testing.T) {
	home := t.TempDir()
	if out, code := runClient(t, home, "set", "xterm"); code != 0 || readConfigValue(t, home, "kitty") != "false" {
		t.Errorf("set xterm: exit %d, %s", code, out)
	}
}
