package doctor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/clonestate"
)

// commonDir makes a folder that looks like a git common dir (it holds HEAD).
func commonDir(t *testing.T, path string) string {
	t.Helper()
	write(t, filepath.Join(path, "HEAD"), "ref: refs/heads/main\n")
	return path
}

// Each known clone of a sandboxed project gets its clone folder granted; a clone that is gone, a
// clone folder that is a link, and one that would cover jackstay's own home are left out.
func TestCloneGrantsAreTheKnownClonesFolders(t *testing.T) {
	base := realPath(t.TempDir())
	// The home is called `jackstay`, so the clone folder of its parent would be the home itself.
	home := filepath.Join(base, "jackstay")
	kept := commonDir(t, filepath.Join(base, "one", ".git"))
	linked := commonDir(t, filepath.Join(base, "two", ".git"))
	if err := os.Symlink(home, clonestate.Folder(linked)); err != nil {
		t.Fatal(err)
	}
	commonDir(t, base)
	gone := filepath.Join(base, "gone", ".git")
	write(t, clonestate.ListPath(home, "app"), strings.Join([]string{kept, gone, linked, base, "relative/.git", kept}, "\n")+"\n")
	grants := CloneGrants(home, []string{"app", "other"}, CloneScope{})
	if len(grants) != 1 || grants[0] != clonestate.Folder(kept) {
		t.Fatalf("clone grants %v", grants)
	}
	// The test cache inside the clone folder, or the evidence of a project that is not sandboxed,
	// are evidence too: the clone folder is then not granted.
	scope := cloneScope(home, []string{"app"}, nil, filepath.Join(clonestate.Folder(kept), "cache", "test"), clonestate.Clone{})
	if grants := CloneGrants(home, []string{"app"}, scope); len(grants) != 0 {
		t.Fatalf("a clone folder holding the test cache was granted: %v", grants)
	}
	scope = cloneScope(filepath.Join(clonestate.Folder(kept), "other-home"), []string{"app"}, []string{"elsewhere"}, "", clonestate.Clone{})
	if grants := CloneGrants(home, []string{"app"}, scope); len(grants) != 0 {
		t.Fatalf("a clone folder holding another project's evidence was granted: %v", grants)
	}
	// The clone setup runs in is granted before it is known.
	fresh := commonDir(t, filepath.Join(base, "fresh", ".git"))
	scope = CloneScope{Current: clonestate.Clone{Marker: "app", Common: fresh}}
	if grants := CloneGrants(home, []string{"app"}, scope); len(grants) != 2 || grants[1] != clonestate.Folder(fresh) {
		t.Fatalf("the current clone: %v", grants)
	}
	if grants := CloneGrants(home, []string{"other"}, scope); len(grants) != 0 {
		t.Fatalf("the current clone of an unsandboxed project: %v", grants)
	}
	all := SandboxGrants(home, []string{"app"}, CloneScope{})
	if all[len(all)-1] != clonestate.Folder(kept) || all[len(all)-2] != filepath.Join(home, "app", "clones") {
		t.Fatalf("grants %v", all)
	}
}

// doctor reports a known clone's folder the sandbox may not write, setup's plan grants it, and
// `jst start`'s question says whether it is granted.
func TestSandboxBlocksCloneState(t *testing.T) {
	base := realPath(t.TempDir())
	home := filepath.Join(base, ".jackstay")
	common := commonDir(t, filepath.Join(base, "clone", ".git"))
	if _, err := clonestate.Remember(home, "app", common); err != nil {
		t.Fatal(err)
	}
	folder := clonestate.Folder(common)
	settings := filepath.Join(base, "settings.json")
	quoted := func(paths []string) string {
		encoded, _ := json.Marshal(paths)
		return string(encoded)
	}
	write(t, settings, `{"sandbox": {"enabled": true, "filesystem": {"allowWrite": `+quoted(stateGrants(home, []string{"app"}))+`}}}`)
	if blocked, _ := SandboxBlocks(settings, home, []string{"app"}); blocked != "" {
		t.Fatalf("the state grants were not enough: %s", blocked)
	}
	blocked, fix := CloneStateBlocks(settings, home, []string{"app"}, CloneScope{})
	if !strings.Contains(blocked, folder) || !strings.Contains(fix, "jst setup") {
		t.Fatalf("clone state: %q %q", blocked, fix)
	}
	if CloneStateGranted(settings, common) {
		t.Fatal("an ungranted clone folder counted as granted")
	}
	report := Report{Facts: map[string]any{"settings": settings, "home": home, "sandbox_projects": []string{"app"}},
		Problems: []Finding{{Kind: "sandbox-blocks-clone-state", Text: blocked, Fix: fix}}}
	item := planSetup(report, base, "/bin/zsh").Items[0]
	if item.Status != "ready" || item.Add != folder || strings.Contains(item.Diff, "receipts") {
		t.Fatalf("setup's plan: %+v", item)
	}
	write(t, settings, `{"sandbox": {"enabled": true, "filesystem": {"allowWrite": `+quoted(SandboxGrants(home, []string{"app"}, CloneScope{}))+`}}}`)
	if blocked, _ := CloneStateBlocks(settings, home, []string{"app"}, CloneScope{}); blocked != "" || !CloneStateGranted(settings, common) {
		t.Fatalf("granted, still blocked: %s", blocked)
	}
	if exposed, _, _ := SandboxWritesEvidence(settings, home, []string{"app"}); exposed != "" {
		t.Fatalf("the clone grant exposes evidence: %s", exposed)
	}
	write(t, settings, `{"sandbox": {"enabled": true, "filesystem": {"allowWrite": `+quoted(SandboxGrants(home, []string{"app"}, CloneScope{}))+
		`, "denyWrite": ["`+filepath.Dir(common)+`/**"]}}}`)
	if blocked, fix := CloneStateBlocks(settings, home, []string{"app"}, CloneScope{}); !strings.Contains(blocked, "denyWrite") || !strings.Contains(fix, "denyWrite") {
		t.Fatalf("denied: %q %q", blocked, fix)
	}
	write(t, settings, `{"sandbox": {"enabled": false}}`)
	if blocked, _ := CloneStateBlocks(settings, home, []string{"app"}, CloneScope{}); blocked != "" || !CloneStateGranted(settings, common) {
		t.Fatalf("sandbox off: %q", blocked)
	}
}
