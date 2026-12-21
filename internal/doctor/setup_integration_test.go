//go:build integration

package doctor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

// A setup preview, and a repair other than the sandbox's, run inside an unknown clone neither make
// its clone folder nor add it to the known clones.
func TestSetupPreviewsLeaveTheCloneUnknown(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": `{"jackstay_schema": 5, "project": "demo"}`})
	prefix := t.TempDir()
	folder := clonestate.Folder(filepath.Join(repo.Root, ".git"))
	list := clonestate.ListPath(repo.Home, homedir.MarkerName("demo"))
	for _, args := range [][]string{{"--plan", "--prefix", prefix}, {"--json", "--prefix", prefix},
		{"--yes", "--select", "path", "--prefix", prefix}} {
		var stdout, stderr bytes.Buffer
		RunSetup(args, strings.NewReader(""), &stdout, &stderr)
		for _, path := range []string{folder, list} {
			if _, err := os.Lstat(path); err == nil {
				t.Fatalf("%v wrote %s\n%s%s", args, path, stdout.String(), stderr.String())
			}
		}
	}
}

// A sandbox repair cut short before the settings are written still leaves the clone known: doctor
// reports its folder and the next setup offers the grant without being run in that clone.
func TestAnInterruptedSandboxRepairLeavesTheCloneKnown(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": `{"jackstay_schema": 5, "project": "demo"}`})
	current, err := clonestate.Find(repo.Root)
	if err != nil || current.Common == "" {
		t.Fatalf("Find: %+v %v", current, err)
	}
	folder := clonestate.Folder(current.Common)
	locked := filepath.Join(t.TempDir(), "claude")
	settings := filepath.Join(locked, "settings.json")
	write(t, settings, `{"sandbox": {"enabled": true}}`)
	report := Report{Facts: map[string]any{"settings": settings, "home": repo.Home, "sandbox_projects": []string{current.Marker},
		"current_clone": current}, Problems: []Finding{{Kind: "sandbox-blocks-clone-state", Text: "blocked", Fix: "setup"}}}
	plan := planSetup(report, t.TempDir(), "/bin/zsh")
	// The settings' folder takes no new file: the backup, and so the settings write, fail.
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	var stdout, stderr bytes.Buffer
	if code := executeSetup(plan, true, map[string]bool{"sandbox": true}, strings.NewReader(""), &stdout, &stderr); code == 0 {
		t.Fatalf("the settings were written: %s", stdout.String())
	}
	if known := clonestate.Known(repo.Home, current.Marker); len(known) != 1 || known[0] != current.Common {
		t.Fatalf("known %v", known)
	}
	if blocked, _ := CloneStateBlocks(settings, repo.Home, []string{current.Marker}, CloneScope{}); !strings.Contains(blocked, folder) {
		t.Fatalf("doctor: %q", blocked)
	}
	delete(report.Facts, "current_clone")
	if item := planSetup(report, t.TempDir(), "/bin/zsh").Items[0]; item.Status != "ready" || !strings.Contains(item.Add, folder) {
		t.Fatalf("setup again: %+v", item)
	}
}

// The clone setup runs in is granted with the known ones; applying the sandbox repair makes its
// folder and adds it to the known clones, applying only the PATH repair does neither.
func TestTheSandboxRepairAddsTheCurrentClone(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": `{"jackstay_schema": 5, "project": "demo"}`})
	current, err := clonestate.Find(repo.Root)
	if err != nil || current.Common == "" {
		t.Fatalf("Find: %+v %v", current, err)
	}
	folder := clonestate.Folder(current.Common)
	settings := filepath.Join(t.TempDir(), "settings.json")
	write(t, settings, `{"sandbox": {"enabled": true}}`)
	report := Report{Facts: map[string]any{"settings": settings, "home": repo.Home, "sandbox_projects": []string{current.Marker},
		"current_clone": current}, Problems: []Finding{{Kind: "sandbox-blocks-clone-state", Text: "blocked", Fix: "setup"}}}
	plan := planSetup(report, t.TempDir(), "/bin/zsh")
	item := plan.Items[0]
	if item.Status != "ready" || !strings.Contains(item.Add, folder) {
		t.Fatalf("plan: %+v", item)
	}
	var stdout, stderr bytes.Buffer
	executeSetup(plan, true, map[string]bool{"path": true}, strings.NewReader(""), &stdout, &stderr)
	if _, err := os.Lstat(folder); err == nil {
		t.Fatal("the PATH repair made the clone folder")
	}
	if code := executeSetup(plan, true, map[string]bool{"sandbox": true}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if known := clonestate.Known(repo.Home, current.Marker); len(known) != 1 || known[0] != current.Common {
		t.Fatalf("known %v", known)
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		t.Fatalf("no clone folder: %v", err)
	}
}
