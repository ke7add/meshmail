package exe

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A program that may not be run from where it lies still starts, from memory.
// Removing the execute bits gives the same "permission denied" as a noexec
// mount does, even for root.
func TestStartWhenNotAllowed(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	src, err := exec.LookPath("echo")
	if err != nil {
		t.Skip(err)
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "prog")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(p).Run(); err == nil {
		t.Skip("this system runs files without the execute bit")
	}
	var out strings.Builder
	calls := 0
	c, err := Start(p, func(path string) *exec.Cmd {
		calls++
		c := exec.Command(path, "it", "ran")
		c.Stdout = &out
		return c
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Wait(); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "it ran" || calls != 2 {
		t.Fatalf("got %q after %d tries", out.String(), calls)
	}
	// A program that is simply not there still reports that.
	if _, err := Start(filepath.Join(t.TempDir(), "none"), func(path string) *exec.Cmd { return exec.Command(path) }); err == nil {
		t.Fatal("a missing program started")
	}
}
