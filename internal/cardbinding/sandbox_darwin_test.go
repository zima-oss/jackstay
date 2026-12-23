//go:build harness

package cardbinding_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestUnderAHarnessSandbox runs the built jst as an agent harness does: in a linked worktree the
// harness made, under a sandbox that lets a session write the repository's shared git folder but not
// git's config, its hooks, any worktree's own config, or the pointers that lead git from the
// session's worktree to them. A change that needs one of those files fails here. It needs macOS and no sandbox around it: `jst test x-harness` (docs/design/implementation.md,
// section 10).
func TestUnderAHarnessSandbox(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "jst")
	if out, err := exec.Command("go", "build", "-o", binary, "github.com/zima-oss/jackstay/cmd/jst").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	t.Run("a worktree the harness made is bound and unbound", func(t *testing.T) {
		session := newSession(t, binary)
		session.jst("cards", "assign", "T-1", "--branch", "session")
		if out := session.jst("cards", "held"); !strings.Contains(out, "T-1\tbranch session\t"+session.worktree+"\n") {
			t.Fatalf("held after the assign: %s", out)
		}
		session.jst("cards", "unassign", "--branch", "session")
		if out := session.jst("cards", "held"); strings.Contains(out, "branch session") {
			t.Fatalf("held after the unassign: %s", out)
		}
	})

	t.Run("a start with a card fetches, branches and binds", func(t *testing.T) {
		session := newSession(t, binary)
		// T-2 is only in the commit the remote gained since the clone.
		other := filepath.Join(session.base, "other")
		session.outside("git", "clone", "-q", filepath.Join(session.base, "remote.git"), other)
		session.write("other/cards/T-2-printer.md", "---\n{\"id\": \"T-2\", \"state\": \"active\"}\n---\n# Printer\n")
		session.outside("git", "-C", other, "add", ".")
		session.outside("git", "-C", other, "commit", "-q", "-m", "T-2")
		session.outside("git", "-C", other, "push", "-q", "origin", "main")

		tree := filepath.Join(session.scratch, "started")
		session.jst("start", "started", "--card", "T-2", "--path", tree)
		want := session.outside("git", "-C", other, "rev-parse", "HEAD")
		if got := session.outside("git", "-C", tree, "rev-parse", "HEAD"); got != want {
			t.Fatalf("started at %s, and the remote is at %s", got, want)
		}
		if out := session.jst("cards", "held"); !strings.Contains(out, "T-2\tbranch started\t"+tree+"\n") {
			t.Fatalf("held: %s", out)
		}
	})

	t.Run("a start works where the known clones cannot be listed", func(t *testing.T) {
		session := newSession(t, binary)
		tree := filepath.Join(session.scratch, "fresh-1")
		out := session.jst("start", "fresh-1", "--path", tree)
		if branch := session.outside("git", "-C", tree, "symbolic-ref", "--short", "HEAD"); branch != "fresh-1\n" {
			t.Fatalf("%s is on %q, not on fresh-1", tree, branch)
		}
		if !strings.Contains(out, "this clone could not be added to the known clones: ") || !strings.Contains(out, session.knownClones()) {
			t.Fatalf("the start does not name the list it could not write: %s", out)
		}
		if _, err := os.Lstat(session.knownClones()); !os.IsNotExist(err) {
			t.Fatalf("the list of known clones is there (%v): the sandbox let it be written", err)
		}
	})
}

// session is one agent session of a harness: a clone of a remote, with the linked worktree the
// session works in, on the branch `session`. Every folder is below base, a temporary folder.
type session struct {
	t       *testing.T
	binary  string
	base    string
	home    string
	scratch string
	// common is the clone's shared git folder, administration the worktree's own folder in it.
	common, administration, worktree string
	// profile is the sandbox's; empty until the clone and the worktree are made.
	profile string
}

// newSession makes the remote, the clone and the worktree outside the sandbox, then checks that the
// sandbox denies what it is to deny.
func newSession(t *testing.T, binary string) *session {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir()) // the sandbox compares real paths
	if err != nil {
		t.Fatal(err)
	}
	clone, seed, remote := filepath.Join(base, "clone"), filepath.Join(base, "seed"), filepath.Join(base, "remote.git")
	made := &session{t: t, binary: binary, base: base, home: filepath.Join(base, "home"), scratch: filepath.Join(base, "scratch"),
		common: filepath.Join(clone, ".git"), administration: filepath.Join(clone, ".git", "worktrees", "session"),
		worktree: filepath.Join(base, "session")}
	for _, folder := range append(made.jackstayFolders(), made.scratch) {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	made.write("home/.gitconfig", "[user]\n\tname = t\n\temail = t@example.invalid\n")
	made.write("seed/jackstay.json", `{"jackstay_schema": 6, "project": "sample", "cards": {"dir": "cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}}`)
	made.write("seed/cards/T-1-parser.md", "---\n{\"id\": \"T-1\", \"state\": \"active\"}\n---\n# Parser\n")
	made.outside("git", "init", "-q", "-b", "main", seed)
	made.outside("git", "-C", seed, "add", ".")
	made.outside("git", "-C", seed, "commit", "-q", "-m", "start")
	made.outside("git", "clone", "-q", "--bare", seed, remote)
	made.outside("git", "clone", "-q", remote, clone)
	made.outside("git", "-C", clone, "worktree", "add", "-q", "-b", "session", made.worktree)
	made.profile = made.grant()

	if out, err := made.inside("/usr/bin/true").CombinedOutput(); err != nil {
		t.Fatalf("sandbox-exec cannot apply the profile (%v): run this outside any other sandbox\n%s", err, out)
	}
	for _, path := range append(made.programChoosing(), made.knownClones()) {
		if err := made.inside("/usr/bin/touch", path).Run(); err == nil {
			t.Fatalf("the sandbox lets %s be written", path)
		}
	}
	return made
}

// jackstayFolders are the folders of jackstay's home such a grant names: working state only. The
// rest of the home, the list of known clones with it, is read-only, so that a session cannot forge
// what a later landing or install trusts.
func (s *session) jackstayFolders() []string {
	home := filepath.Join(s.home, ".jackstay")
	folders := []string{filepath.Join(home, ".trash"), filepath.Join(home, "sample", "telemetry"), filepath.Join(home, "sample", "ids")}
	for _, name := range []string{"telemetry", "procs", "chat", "session-chat", "context-brief", "heavy-suite.lock",
		"heavy-suite.lock.queue", "heavy-suite.lock.holder"} {
		folders = append(folders, filepath.Join(home, ".all", name))
	}
	return folders
}

func (s *session) knownClones() string {
	return filepath.Join(s.home, ".jackstay", "sample", "clones")
}

// programChoosing are the files through which the session's checkout chooses the programs git runs.
// Git runs outside the sandbox too, so a session that wrote one would run a program of its choice
// there. The pointers are the session's own: those of another worktree, one made later included, stay
// writable, since `git worktree add` writes them.
func (s *session) programChoosing() []string {
	return []string{
		filepath.Join(s.common, "hooks"),                   // the programs git runs by itself
		filepath.Join(s.common, "config"),                  // names programs: core.hooksPath, filters, aliases
		filepath.Join(s.common, "config.lock"),             // git writes it, then renames it over config
		filepath.Join(s.common, "config.worktree"),         // the same settings for the main checkout alone
		filepath.Join(s.administration, "config.worktree"), // and for the session's worktree
		filepath.Join(s.worktree, ".git"),                  // leads git from the worktree to its own folder
		filepath.Join(s.administration, "commondir"),       // leads git from there to the shared folder
		filepath.Join(s.common, "commondir"),               // would lead git from the shared folder to another
	}
}

// grant is the sandbox profile. Everything is readable. Writable are the worktree, the shared git
// folder, jackstay's working folders and scratch, which stands for the machine's temporary folders;
// not the programChoosing files nor any worktree's config.worktree, and the folders above the
// session's own files cannot be moved away.
func (s *session) grant() string {
	filters := func(kind string, paths ...string) string {
		var made strings.Builder
		for _, path := range paths {
			fmt.Fprintf(&made, " (%s %q)", kind, path)
		}
		return made.String()
	}
	writable := append(s.jackstayFolders(), s.worktree, s.common, s.scratch)
	return strings.Join([]string{
		"(version 1)",
		"(allow default)",
		"(deny file-write*)",
		`(allow file-write* (literal "/dev/null")` + filters("subpath", writable...) + ")",
		"(deny file-write*" + filters("subpath", s.programChoosing()...) + ")",
		// Every worktree's config.worktree, that of one made later included.
		`(deny file-write* (regex #"/clone/[.]git/worktrees/[^/]+/config[.]worktree(/|$)"))`,
		"(deny file-write-unlink" + filters("literal", s.worktree, s.common, filepath.Dir(s.administration), s.administration) + ")",
	}, "\n")
}

// inside is a command of the session, under the sandbox.
func (s *session) inside(program string, args ...string) *exec.Cmd {
	return s.command("/usr/bin/sandbox-exec", append([]string{"-p", s.profile, program}, args...)...)
}

// jst runs the built jst under the sandbox and gives its output; it must exit 0.
func (s *session) jst(args ...string) string {
	s.t.Helper()
	return s.succeeds("jst", args, s.inside(s.binary, args...))
}

// outside runs what is done outside the sandbox, by the harness or a person; it must exit 0.
func (s *session) outside(program string, args ...string) string {
	s.t.Helper()
	return s.succeeds(program, args, s.command(program, args...))
}

// command is a command in the session's worktree (in base before there is one), with a home of its own.
func (s *session) command(program string, args ...string) *exec.Cmd {
	command := exec.Command(program, args...)
	command.Dir = s.base
	if s.profile != "" {
		command.Dir = s.worktree
	}
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + s.home, "JACKSTAY_HOME=" + filepath.Join(s.home, ".jackstay"),
		"GIT_CONFIG_NOSYSTEM=1", "TMPDIR=" + s.scratch}
	return command
}

func (s *session) succeeds(program string, args []string, command *exec.Cmd) string {
	s.t.Helper()
	out, err := command.CombinedOutput()
	if err != nil {
		s.t.Fatalf("%s %v: %v\n%s", program, args, err, out)
	}
	return string(out)
}

// write writes a file outside the sandbox, by its path below base.
func (s *session) write(name, text string) {
	s.t.Helper()
	place := filepath.Join(s.base, name)
	if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(place, []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
}
