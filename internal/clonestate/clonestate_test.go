package clonestate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func commonDir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Remember appends a clone once and makes its folder; Known reads the list back, each clone once,
// leaving out what no longer is a git common dir.
func TestRememberAndKnown(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	one := commonDir(t, filepath.Join(base, "one", ".git"))
	two := commonDir(t, filepath.Join(base, "two", ".git"))
	for _, step := range []struct {
		common string
		added  bool
	}{{one, true}, {two, true}, {one, false}, {one + "/", false}} {
		added, err := Remember(home, "app", step.common)
		if err != nil || added != step.added {
			t.Fatalf("Remember(%s): %v %v, want added %v", step.common, added, err, step.added)
		}
	}
	if info, err := os.Stat(Folder(one)); err != nil || !info.IsDir() {
		t.Fatalf("the clone folder was not made: %v", err)
	}
	if got := strings.Join(Known(home, "app"), ","); got != one+","+two {
		t.Fatalf("known %s", got)
	}
	if err := os.RemoveAll(filepath.Join(base, "two")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(Known(home, "app"), ","); got != one {
		t.Fatalf("a vanished clone is still known: %s", got)
	}
	if known := Known(home, "other"); known != nil {
		t.Fatalf("a project without a list: %v", known)
	}
	for _, bad := range []string{"relative/.git", one + "\nsecond"} {
		if _, err := Remember(home, "app", bad); err == nil {
			t.Errorf("Remember(%q) accepted", bad)
		}
	}
	data, err := os.ReadFile(ListPath(home, "app"))
	if err != nil || string(data) != one+"\n"+two+"\n" {
		t.Fatalf("list %q %v", data, err)
	}
}
