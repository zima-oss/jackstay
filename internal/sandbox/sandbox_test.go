package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/clonestate"
)

// place is a jackstay home, the account's settings and one clone of the project `app`, in fresh folders.
type place struct {
	t             *testing.T
	base, home    string
	account, main string
	clone         clonestate.Clone
}

func newPlace(t *testing.T) *place {
	t.Helper()
	base := realPath(t.TempDir())
	made := &place{t: t, base: base, home: filepath.Join(base, ".jackstay"), account: filepath.Join(base, "account.json"), main: filepath.Join(base, "app")}
	made.clone = clonestate.Clone{Marker: "app", Common: filepath.Join(made.main, ".git")}
	return made
}

func (made *place) write(path, content string) {
	made.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		made.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		made.t.Fatal(err)
	}
}

func (made *place) scope() Scope { return NewScope(made.account, made.home, made.clone, nil, "") }

// files are the account's, the project's and the local settings file.
func (made *place) files() []string {
	scope := made.scope()
	return []string{scope.Account, scope.Project, scope.Local}
}

// settings is a settings file with the sandbox on, and these lists.
func settings(allow, deny []string) string {
	encoded, _ := json.Marshal(map[string]any{"sandbox": map[string]any{"enabled": true,
		"filesystem": map[string]any{"allowWrite": append([]string{}, allow...), "denyWrite": append([]string{}, deny...)}}})
	return string(encoded)
}

func TestGrantsAreThisProjectsAndThisClones(t *testing.T) {
	made := newPlace(t)
	made.write(filepath.Join(made.home, "other", "guard-seen"), made.main)
	made.write(filepath.Join(made.home, "app", "clones"), filepath.Join(made.base, "second", ".git")+"\n")
	var want []string
	for _, name := range []string{".all/telemetry", ".all/procs", ".all/chat", ".all/session-chat", ".all/context-brief", ".all/heavy-suite.lock",
		".all/heavy-suite.lock.queue", ".all/heavy-suite.lock.holder", ".trash", "app/telemetry", "app/ids", "app/clones"} {
		want = append(want, filepath.Join(made.home, name))
	}
	want = append(want, filepath.Join(made.main, ".git", "jackstay"))
	if grants := made.scope().Grants(); !slices.Equal(grants, want) {
		t.Fatalf("grants %v", grants)
	}
	for _, clone := range []clonestate.Clone{{}, {Marker: "app", Common: filepath.Join(made.base, "bare.git")}} {
		scope := NewScope(made.account, made.home, clone, nil, "")
		if scope.InProject() || len(scope.Grants()) != 0 {
			t.Errorf("%+v: grants %v", clone, scope.Grants())
		}
	}
}

// A clone folder that is a link, or that holds evidence or lies in it, is not granted.
func TestACloneFolderThatReachesEvidenceIsNotGranted(t *testing.T) {
	made := newPlace(t)
	folder := clonestate.Folder(made.clone.Common)
	if scope := NewScope(made.account, made.home, made.clone, nil, filepath.Join(folder, "cache", "test")); len(scope.cloneGrants()) != 0 {
		t.Fatal("a clone folder holding the test cache was granted")
	}
	if scope := NewScope(made.account, filepath.Join(folder, "home"), made.clone, []string{"other"}, ""); len(scope.cloneGrants()) != 0 {
		t.Fatal("a clone folder holding the evidence was granted")
	}
	made.write(filepath.Join(made.home, "x"), "")
	if err := os.MkdirAll(made.clone.Common, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(made.home, folder); err != nil {
		t.Fatal(err)
	}
	if grants := made.scope().cloneGrants(); len(grants) != 0 {
		t.Fatalf("a linked clone folder was granted: %v", grants)
	}
}

// The strongest file that says so turns the sandbox on or off: local, then the project's, then the account's.
func TestWhichFileTurnsTheSandboxOn(t *testing.T) {
	const on, off, silent = `{"sandbox": {"enabled": true}}`, `{"sandbox": {"enabled": false}}`, `{}`
	for _, tc := range []struct {
		name                    string
		account, project, local string
		want                    bool
	}{
		{"nothing", "", "", "", false},
		{"the account", on, "", "", true},
		{"only locally", "", "", on, true},
		{"only in the project", silent, on, silent, true},
		{"off locally", on, on, off, false},
		{"off in the project", on, off, "", false},
		{"on locally over the project", off, off, on, true},
		{"a value that is no boolean says nothing", on, "", `{"sandbox": {"enabled": "no"}}`, true},
		{"a file that cannot be read says nothing", on, "", `{`, true},
		{"only a file that cannot be read", "", "", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			made := newPlace(t)
			for index, content := range []string{tc.account, tc.project, tc.local} {
				if content != "" {
					made.write(made.files()[index], content)
				}
			}
			scope := made.scope()
			blocked, fix := scope.BlocksState()
			if scope.Enabled() != tc.want || (blocked != "") != tc.want || (fix != "") != tc.want {
				t.Fatalf("enabled %v, want %v; %q; %q", scope.Enabled(), tc.want, blocked, fix)
			}
		})
	}
}

func TestWhichEntriesGrantTheState(t *testing.T) {
	made := newPlace(t)
	if err := os.MkdirAll(made.home, 0o700); err != nil {
		t.Fatal(err)
	}
	above := filepath.Dir(made.base)
	for _, tc := range []struct {
		name        string
		allow, deny []string
		blocks      bool
	}{
		{"nothing", nil, nil, true},
		{"the folder itself", []string{made.home}, nil, false},
		{"its parent with /**", []string{made.base + "/**"}, nil, false},
		{"a star in the middle", []string{above + "/*/.jackstay"}, nil, false},
		{"a star that does not match", []string{made.base + "/x*"}, nil, true},
		{"a relative entry", []string{".jackstay"}, nil, true},
		{"denied wins", []string{made.home}, []string{made.base}, true},
		{"denied inside", []string{made.home}, []string{made.home + "/.all/**"}, true},
		{"denied inside through a star", []string{made.home}, []string{above + "/*/.jackstay/.all/**"}, true},
		{"denied beside, not inside", []string{made.home}, []string{above + "/*/.other/**"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			made.write(made.scope().Local, settings(tc.allow, tc.deny))
			if blocked, fix := made.scope().BlocksState(); (blocked != "") != tc.blocks || (fix != "") != tc.blocks {
				t.Fatalf("blocks %v, want %v: %s; fix %q", blocked != "", tc.blocks, blocked, fix)
			}
		})
	}
	// /tmp is /private/tmp on the Mac: a pattern through the link covers the real folder.
	if linked, err := filepath.EvalSymlinks("/tmp"); err == nil && linked != "/tmp" {
		folder, err := os.MkdirTemp("/tmp", "jackstay-sandbox.")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(folder)
		made.home = folder
		made.write(made.scope().Local, settings([]string{"/tmp/*"}, nil))
		if blocked, _ := made.scope().BlocksState(); blocked != "" {
			t.Fatalf("/tmp/* did not cover %s: %s", folder, blocked)
		}
	}
}

// Only the local file grants: the same entries in the account's open the folders to every project,
// and those in the committed file do not reach a session opened in a subdirectory.
func TestOnlyTheLocalFileGrants(t *testing.T) {
	made := newPlace(t)
	grants := made.scope().Grants()
	for _, path := range made.files() {
		made.write(path, settings(grants, nil))
		scope := made.scope()
		state, stateFix := scope.BlocksState()
		clone, cloneFix := scope.BlocksCloneState()
		if path != scope.Local {
			if !strings.Contains(state, filepath.Join(made.home, "app", "ids")) || !strings.Contains(clone, clonestate.Folder(made.clone.Common)) ||
				!strings.Contains(stateFix, scope.Local) || !strings.Contains(cloneFix, scope.Local) || scope.Fix() != stateFix {
				t.Errorf("%s counted: %q %q; %q %q", path, state, stateFix, clone, cloneFix)
			}
			made.write(path, settings(nil, nil))
		} else if state != "" || clone != "" || scope.Fix() != "" {
			t.Errorf("%s: %q %q", path, state, clone)
		}
		if exposed, _ := scope.WritesEvidence(); exposed != "" {
			t.Errorf("the grants expose evidence: %s", exposed)
		}
	}
}

// Two projects with their own grants: neither counts, or is offered, the other's.
func TestProjectsDoNotSeeEachOthersGrants(t *testing.T) {
	made := newPlace(t)
	made.write(made.account, settings(nil, nil))
	made.write(made.scope().Local, settings(made.scope().Grants(), nil))
	other := NewScope(made.account, made.home, clonestate.Clone{Marker: "other", Common: filepath.Join(made.base, "other", ".git")}, nil, "")
	blocked, _ := other.BlocksState()
	if !strings.Contains(blocked, filepath.Join(made.home, "other", "ids")) || strings.Contains(blocked, filepath.Join(made.home, "app")) {
		t.Fatalf("the other project: %q", blocked)
	}
	if blocked, _ := made.scope().BlocksState(); blocked != "" {
		t.Fatalf("the first project: %q", blocked)
	}
}

// A denyWrite entry of any file stops a grant. It may protect more than jackstay's state, so the fix
// names the entry and its file and never tells the owner to take it out.
func TestADenyInAnyFileStopsAGrant(t *testing.T) {
	for index, name := range []string{"account", "project", "local"} {
		t.Run(name, func(t *testing.T) {
			made := newPlace(t)
			path := made.files()[index]
			made.write(made.scope().Local, settings(made.scope().Grants(), nil))
			allow := []string(nil)
			if path == made.scope().Local {
				allow = made.scope().Grants()
			}
			denied := []string{made.home + "/.all/**", filepath.Dir(made.clone.Common) + "/**"}
			made.write(path, settings(allow, denied))
			state, stateFix := made.scope().BlocksState()
			clone, cloneFix := made.scope().BlocksCloneState()
			if !strings.Contains(state, denied[0]) || !strings.Contains(stateFix, path) || !strings.Contains(stateFix, "JACKSTAY_HOME") ||
				!strings.Contains(clone, denied[1]) || !strings.Contains(cloneFix, path) || strings.Contains(cloneFix, "JACKSTAY_HOME") {
				t.Fatalf("%q; %q; %q; %q", state, stateFix, clone, cloneFix)
			}
			for _, fix := range []string{stateFix, cloneFix} {
				if !strings.Contains(fix, "still protects") || strings.Contains(fix, "remove") || strings.Contains(fix, "delete") {
					t.Errorf("the fix: %s", fix)
				}
			}
			if _, _, err := made.scope().Prepare(nil); err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("Prepare: %v", err)
			}
		})
	}
}

// An entry in any file that lets the sandbox write evidence, any project's, is reported with its
// file; a denyWrite entry of any file covers it.
func TestEvidenceTheSandboxMayWrite(t *testing.T) {
	for index, name := range []string{"account", "project", "local"} {
		t.Run(name, func(t *testing.T) {
			made := newPlace(t)
			path := made.files()[index]
			receipts := filepath.Join(made.home, "older", "receipts")
			made.write(filepath.Join(receipts, "key.json"), "{}")
			made.write(path, settings([]string{receipts + "/*.json"}, nil))
			exposed, fix := made.scope().WritesEvidence()
			if !strings.Contains(exposed, receipts) || !strings.Contains(fix, "narrow "+entryIn(receipts+"/*.json", path)) {
				t.Errorf("another project's receipts: %q %q", exposed, fix)
			}
			made.write(path, settings([]string{made.home}, nil))
			exposed, fix = made.scope().WritesEvidence()
			if !strings.Contains(exposed, filepath.Join(made.home, "app", "receipts")) || !strings.Contains(exposed, filepath.Join(made.home, ".all", "runs.jsonl")) ||
				strings.Count(exposed, path) != 1 || strings.HasPrefix(fix, "remove") == (name == "local") || !strings.Contains(fix, "jst setup") {
				t.Errorf("the whole home: %q %q", exposed, fix)
			}
			var denied []string
			for _, name := range []string{"app/receipts", "app/reviews", "older/receipts", "older/reviews", ".all/runs.jsonl", ".all/runs.1.jsonl", ".all/reviews", ".all/review-pool",
				".all/delivery", ".all/expected-projects"} {
				denied = append(denied, filepath.Join(made.home, name))
			}
			made.write(path, settings([]string{made.home}, denied))
			if exposed, _ := made.scope().WritesEvidence(); exposed != "" {
				t.Errorf("denied evidence counted as exposed: %s", exposed)
			}
		})
	}
}

// The cache's test/ folder is evidence, however a grant reaches it.
func TestTheCacheTestFolderIsEvidence(t *testing.T) {
	made := newPlace(t)
	cache := filepath.Join(made.base, "cache", "test")
	scope := func() Scope { return NewScope(made.account, made.home, made.clone, nil, cache) }
	for _, entry := range []string{filepath.Dir(cache), cache, cache + "/*.json"} {
		made.write(made.account, settings([]string{entry}, nil))
		if exposed, fix := scope().WritesEvidence(); !strings.Contains(exposed, cache) || !strings.Contains(fix, entry) {
			t.Errorf("%s: %q %q", entry, exposed, fix)
		}
		made.write(made.account, settings([]string{entry}, []string{cache}))
		if exposed, _ := scope().WritesEvidence(); exposed != "" {
			t.Errorf("%s: a denied cache counted as exposed: %s", entry, exposed)
		}
	}
}

// What an earlier setup left in the account's file: entries under the home and clone folders, not
// the home itself, which is evidence's concern, nor a person's own.
func TestAccountLeftovers(t *testing.T) {
	made := newPlace(t)
	left := []string{made.home + "/.all/telemetry", made.home + "/gone/ids/**", "/elsewhere/.git/jackstay"}
	own := []string{made.home, made.home + "/**", made.home + "-other/x", "/elsewhere/jackstay", "/elsewhere/.git", "relative"}
	made.write(made.account, settings(append(slices.Clone(own), left...), nil))
	made.write(made.scope().Local, settings(made.scope().Grants(), nil))
	if found := made.scope().AccountLeftovers(); !slices.Equal(found, left) {
		t.Fatalf("left %v", found)
	}
}

// A path with no root above it ends the search for a covering entry.
func TestCoveringARelativePathEnds(t *testing.T) {
	found := make(chan string, 1)
	go func() { found <- covering([]any{"/x"}, "relative/path") }()
	select {
	case entry := <-found:
		if entry != "" {
			t.Fatalf("covered by %q", entry)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("covering did not end")
	}
}
