package landed

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	settings "github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

// The one rule for which copy of cards.branch is read: the remote's, unless the local branch is
// ahead of it; github.remote's first when it is set, else origin's.
func TestTheBranchRule(t *testing.T) {
	const local, origin, upstream = "refs/heads/main", "refs/remotes/origin/main", "refs/remotes/upstream/main"
	repo := testrepo.New(t, map[string]string{"a.txt": "a\n"})
	base := repo.Git("rev-parse", "HEAD")
	ahead := repo.Commit("ahead", map[string]string{"a.txt": "b\n"})
	repo.Git("checkout", "-q", "--detach", base)
	apart := repo.Commit("apart", map[string]string{"a.txt": "c\n"})
	repo.Git("remote", "add", "origin", repo.Root)
	repo.Git("remote", "add", "upstream", repo.Root)
	for _, row := range []struct {
		name       string
		refs       map[string]string
		configured string
		want       string
	}{
		{"only remote", map[string]string{origin: base}, "", origin},
		{"only local", map[string]string{local: base}, "", local},
		{"local behind", map[string]string{local: base, origin: ahead}, "", origin},
		{"local ahead", map[string]string{local: ahead, origin: base}, "", local},
		{"gone apart", map[string]string{local: ahead, origin: apart}, "", origin},
		{"origin before another", map[string]string{origin: base, upstream: ahead}, "", origin},
		{"github.remote before origin", map[string]string{local: base, origin: ahead, upstream: apart}, "upstream", upstream},
		{"local ahead of github.remote", map[string]string{local: ahead, origin: apart, upstream: base}, "upstream", local},
		{"github.remote without the branch", map[string]string{origin: ahead}, "upstream", origin},
		{"no such branch", nil, "", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			for _, ref := range []string{local, origin, upstream} {
				if commit := row.refs[ref]; commit != "" {
					repo.Git("update-ref", ref, commit)
				} else {
					repo.Git("update-ref", "-d", ref)
				}
			}
			checkout := settings.Config{}
			if row.configured != "" {
				checkout["github"] = map[string]any{"remote": row.configured}
			}
			got, err := ResolveBranch(gitDir(repo.Root), checkout)
			if got != row.want || (err == nil) != (row.want != "") {
				t.Errorf("read from %q (%v), want %q", got, err, row.want)
			}
		})
	}
}

// twoRemotes is a repository whose main says something else on each of its remotes, origin and
// upstream, and whose `github` section (its JSON) names upstream.
func twoRemotes(t *testing.T, github string) {
	t.Helper()
	repo := testrepo.New(t, map[string]string{
		"jackstay.json":           strings.Replace(config("pr"), `"cards"`, `"github": `+github+`, "cards"`, 1),
		"docs/tasks/APP-150-a.md": card("open", "[]")})
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-02T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-02T00:00:00Z")
	base := repo.Git("rev-parse", "HEAD")
	for remote, subject := range map[string]string{"origin": "on the fork", "upstream": "on the project"} {
		repo.Git("remote", "add", remote, repo.Root)
		repo.Git("checkout", "-q", "--detach", base)
		repo.Git("update-ref", "refs/remotes/"+remote+"/main", repo.Commit(subject+"\n\nCard: APP-150", map[string]string{"s": subject}))
	}
}

// `jst cards` reads the branch by the same rule: github.remote's copy, not origin's.
func TestCardsReadsGithubRemote(t *testing.T) {
	twoRemotes(t, `{"account": "someone", "remote": "upstream"}`)
	out, errs, code := cardsRun(t, "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if got := strings.Join(landedOf(t, out)["APP-150"], "|"); got != "on the project" {
		t.Errorf("landed %q", got)
	}
}

// A mistake elsewhere in `github` makes its remote unknown: `jst cards` and `jst lint range` refuse,
// naming it, and never read origin's copy in place of the one the section names.
func TestAnUnusableGithubSectionIsRefusedNotIgnored(t *testing.T) {
	for github, problem := range map[string]string{
		`{"account": "not a login", "remote": "upstream"}`: "`github.account` is not a GitHub login",
		`{"remote": "upstream"}`:                           "`github.account` is missing",
	} {
		twoRemotes(t, github)
		if out, errs, code := cardsRun(t, "--json"); code != 2 || out != "" || !strings.Contains(errs, problem) {
			t.Errorf("jst cards with %s: exit %d: %s %s", github, code, out, errs)
		}
		var out, errs bytes.Buffer
		if code := runRange([]string{"HEAD~1..HEAD"}, nil, &out, &errs); code != 2 || !strings.Contains(errs.String(), problem) {
			t.Errorf("jst lint range with %s: exit %d: %s %s", github, code, &out, &errs)
		}
	}
}

// policyFile is a jackstay.json whose cards section has more members.
func policyFile(id, more string) string {
	return `{"jackstay_schema": 6, "cards": {"dir": "docs/tasks", "id": "` + id + `", "unit": "commit", "since": "2026-03-01"` + more + `}}`
}

// The policy is the committed file's on cards.branch, while the work branch's committed file and
// its working copy each say otherwise; unset, exclusive is off and binding_defaults on, whatever
// cards.unit says. The card files are the work revision's first, then that branch's.
func TestThePolicyIsReadFromCardsBranch(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": policyFile("T-[0-9]+", ""), "docs/tasks/T-1-a.md": card("open", "[]")})
	git := gitDir(repo.Root)
	read := func() Policy {
		t.Helper()
		_, checkout, err := settings.Load(repo.Root, []string{"cards", "github"})
		if err != nil {
			t.Fatal(err)
		}
		policy, err := ReadPolicy(git, checkout)
		if err != nil {
			t.Fatal(err)
		}
		return policy
	}
	if policy := read(); policy.Exclusive || !policy.BindingDefaults || policy.Unbindable["main"] != "cards.branch" || len(policy.Unbindable) != 1 {
		t.Errorf("unset: %+v", policy)
	}
	repo.Git("switch", "-q", "-c", "work")
	work := repo.Commit("other rules", map[string]string{
		"jackstay.json":       policyFile("X-[0-9]+", `, "exclusive": true, "binding_defaults": false`),
		"docs/tasks/T-1-a.md": card("done", "[]"), "docs/tasks/T-2-b.md": card("open", "[]")})
	repo.Write(map[string]string{"jackstay.json": policyFile("Y-[0-9]+", `, "exclusive": true, "binding_defaults": false`)})
	policy := read()
	if policy.Exclusive || !policy.BindingDefaults || !policy.Rules.ID.MatchString("T-1") || policy.Ref != "refs/heads/main" {
		t.Errorf("read from the work branch or its checkout: %+v", policy)
	}
	found, err := policy.CardFiles(git, work, []string{"T-1", "T-2", "T-3"})
	if err != nil || len(found) != 2 || found["T-1"] != (CardFile{work, "docs/tasks/T-1-a.md"}) || found["T-2"].Commit != work {
		t.Errorf("card files %v %v", found, err)
	}
	if found, err := policy.CardFiles(git, "", []string{"T-1", "T-2"}); err != nil || len(found) != 1 || found["T-1"].Commit != policy.Commit {
		t.Errorf("card files with no work revision: %v %v", found, err)
	}

	repo.Git("update-ref", "refs/heads/main", work)
	repo.Write(map[string]string{"jackstay.json": policyFile("T-[0-9]+", "")})
	if policy := read(); !policy.Exclusive || policy.BindingDefaults || !policy.Rules.ID.MatchString("X-1") {
		t.Errorf("once main says so: %+v", policy)
	}
}

// A cards.branch whose file has no `cards` section, or an unusable one, is said with its ref.
func TestAPolicyThatCannotBeRead(t *testing.T) {
	for file, want := range map[string]string{
		`{"jackstay_schema": 6}`: "has no `cards` section",
		`{"jackstay_schema": 5, "cards": {"dir": "docs/tasks", "id": "T-[0-9]+", "unit": "pr", "since": "2026-03-01", "exclusive": true}}`: "`\"jackstay_schema\": 6`",
		policyFile("T-[0-9]+", `, "exclusive": "yes"`): "`cards.exclusive`",
		`{`: "cannot be used",
	} {
		repo := testrepo.New(t, map[string]string{"jackstay.json": file})
		if policy, err := ReadPolicy(gitDir(repo.Root), settings.Config{}); err == nil || !strings.Contains(err.Error(), want) ||
			!strings.Contains(err.Error(), "refs/heads/main") {
			t.Errorf("%s: %+v %v", file, policy, err)
		}
	}
}

// git failing while cards.branch is looked up is its own error, never "no such branch", nor another
// copy of the branch read in its place.
func TestAFailedLookupIsNotAnAbsentBranch(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"a.txt": "a\n"})
	repo.Git("remote", "add", "origin", repo.Root)
	repo.Git("update-ref", "refs/remotes/origin/main", "HEAD")
	for _, question := range []string{"refs/remotes/origin/main^{commit}", "refs/heads/main^{commit}", "--is-ancestor"} {
		program := filepath.Join(t.TempDir(), "git")
		script := "#!/bin/sh\nfor word; do\n  if [ \"$word\" = '" + question + "' ]; then echo 'disk trouble' >&2; exit 128; fi\ndone\nexec git \"$@\"\n"
		if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		git := gitDir(repo.Root)
		git.Git = program
		_, err := ReadPolicy(git, settings.Config{})
		var none *NoSectionError
		if err == nil || errors.As(err, &none) || !strings.Contains(err.Error(), "disk trouble") {
			t.Errorf("git fails on %s: %v", question, err)
		}
	}
	var none *NoSectionError
	repo.Git("branch", "-m", "main", "trunk")
	repo.Git("update-ref", "-d", "refs/remotes/origin/main")
	if _, err := ReadPolicy(gitDir(repo.Root), settings.Config{}); !errors.As(err, &none) {
		t.Errorf("no such branch: %v", err)
	}
}
