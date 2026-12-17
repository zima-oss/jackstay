package install

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/layout"
)

func TestCompare(t *testing.T) {
	for _, tc := range []struct {
		left, right string
		want        int
	}{{"0.5.0", "0.4.3", 1}, {"0.4.3", "0.5.0", -1}, {"0.10.0", "0.9.9", 1}, {"1.0", "1.0.0", 0}, {"0.4.3", "0.4.3", 0},
		// A pre-release orders before its release, and pre-releases by their identifiers (#133).
		{"0.6.0", "0.6.0-dev.4", 1}, {"0.6.0-dev.4", "0.6.0", -1}, {"0.6.0-dev.3", "0.6.0-dev.4", -1},
		{"0.6.0-dev.10", "0.6.0-dev.9", 1}, {"0.6.0-dev.4", "0.5.11", 1}, {"0.6.0-dev.4", "0.6.0-dev.4", 0}} {
		if got := Compare(tc.left, tc.right); got != tc.want {
			t.Errorf("Compare(%s, %s) = %d, want %d", tc.left, tc.right, got, tc.want)
		}
	}
}

// A release candidate reads the schema of its release, as a binary and as a pin (W-152); the
// schema-6 release is written here as S0 will name it.
func TestCompareCore(t *testing.T) {
	const schema6Release = "0.8.0"
	for _, tc := range []struct {
		left, right string
		want        int
	}{{"0.8.0-rc.1", schema6Release, 0}, {"0.8.0-rc.2", schema6Release, 0}, {"0.8.0", schema6Release, 0},
		{"0.7.3", schema6Release, -1}, {"0.8.1-rc.1", schema6Release, 1}, {"0.7.2-dev.4", "0.7.2", 0},
		{"0.8.0-rc.1+build.5", "0.8.0", 0}, {"not a version", "0.8.0", -1}} {
		if got := CompareCore(tc.left, tc.right); got != tc.want {
			t.Errorf("CompareCore(%s, %s) = %d, want %d", tc.left, tc.right, got, tc.want)
		}
	}
	// Installs still order candidates by their identifiers, and before the release.
	if Compare("0.8.0-rc.1", "0.8.0-rc.2") >= 0 || Compare("0.8.0-rc.2", "0.8.0") >= 0 {
		t.Error("Compare no longer orders candidates before their release")
	}
}

func TestGoingBack(t *testing.T) {
	live := func(text string) layout.State {
		return layout.State{Live: &layout.Folder{Version: text}}
	}
	never := func(string, string) bool { return false }
	prefix := t.TempDir()
	if problem := goingBack(live("0.5.0 (abc)"), "0.4.3 (626b40c)", prefix, false, never); !strings.Contains(problem, "--older") {
		t.Errorf("an older version taken without --older: %q", problem)
	}
	if problem := goingBack(live("0.5.0 (abc)"), "0.4.3 (626b40c)", AccountPrefix(), true, never); problem != "" {
		t.Errorf("an older version refused with --older: %s", problem)
	}
	if problem := goingBack(live("0.6.0-dev.4 (abc)"), "0.6.0 (def)", prefix, false, never); problem != "" {
		t.Errorf("a release refused over its own pre-release: %s", problem)
	}
	if problem := goingBack(live("0.5.0 (abc)"), "0.5.1 (def)", prefix, false, never); problem != "" {
		t.Errorf("a newer version refused: %s", problem)
	}
	if problem := goingBack(live("0.5.0 (abc)"), "0.5.0 (def)", prefix, false, never); problem != "" {
		t.Errorf("one version from two commits refused outside the account's prefix: %s", problem)
	}
	if problem := goingBack(live("0.5.0 (abc)"), "0.5.0 (def)", AccountPrefix(), false, never); !strings.Contains(problem, "does not descend") {
		t.Errorf("one version from unrelated commits taken into the account's prefix: %q", problem)
	}
	asked := ""
	descends := func(ancestor, commit string) bool { asked = ancestor + ".." + commit; return true }
	if problem := goingBack(live("0.5.0 (abc)"), "0.5.0 (def)", AccountPrefix(), false, descends); problem != "" || asked != "abc..def" {
		t.Errorf("a descendant build of the live version refused (%q, asked %q)", problem, asked)
	}
	if problem := goingBack(live("0.5.0 (abc)"), "0.5.0 (def)", AccountPrefix(), true, never); problem != "" {
		t.Errorf("one version from unrelated commits refused with --older: %s", problem)
	}
	// Between candidates main carries the last candidate's version (W-152): a build of a later
	// commit is taken, one of an unrelated commit needs --older, and an older candidate too.
	if problem := goingBack(live("0.8.0-rc.1 (abc)"), "0.8.0-rc.1 (def)", AccountPrefix(), false, descends); problem != "" {
		t.Errorf("a descendant build of the live candidate refused: %s", problem)
	}
	if problem := goingBack(live("0.8.0-rc.1 (abc)"), "0.8.0-rc.1 (def)", AccountPrefix(), false, never); !strings.Contains(problem, "--older") {
		t.Errorf("a build of an unrelated commit with the live candidate's version taken: %q", problem)
	}
	if problem := goingBack(live("0.8.0-rc.2 (abc)"), "0.8.0-rc.1 (def)", prefix, false, never); !strings.Contains(problem, "--older") {
		t.Errorf("an older candidate taken without --older: %q", problem)
	}
	if problem := goingBack(live("0.8.0-rc.2 (abc)"), "0.8.0 (def)", prefix, false, never); problem != "" {
		t.Errorf("a release refused over its candidate: %s", problem)
	}
	// A `go install …@v0.5.0` build is named by its tag; with no checkout to read, it and a build
	// named by a hash are two commits of one version, in either order.
	for _, pair := range [][2]string{{"0.5.0 (abc)", "0.5.0 (v0.5.0)"}, {"0.5.0 (v0.5.0)", "0.5.0 (abc)"}} {
		if problem := goingBack(live(pair[0]), pair[1], AccountPrefix(), false, never); !strings.Contains(problem, "two commits") {
			t.Errorf("%s over %s taken: %q", pair[1], pair[0], problem)
		}
	}
	if problem := goingBack(layout.State{}, "0.1.0 (a)", prefix, false, never); problem != "" {
		t.Errorf("a fresh prefix refused: %s", problem)
	}
}

func TestFindCheckout(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module "+Module+"\n\ngo 1.27.0\n"), 0o644)
	deep := filepath.Join(root, "internal", "x")
	os.MkdirAll(deep, 0o755)
	if got := FindCheckout(deep); got != root {
		t.Fatalf("FindCheckout = %q", got)
	}
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "go.mod"), []byte("module example.com/other\n"), 0o644)
	if got := FindCheckout(other); got != "" && got == other {
		t.Fatalf("another module taken for jst: %q", got)
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{{"extra"}, {"--checkout", "a", "--binary", "b"}, {"--nope"}} {
		var stderr bytes.Buffer
		if code := Run(args, nil, &stderr, &stderr); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	var stderr bytes.Buffer
	if code := RunUninstall([]string{"--prefix"}, nil, &stderr, &stderr); code != 2 {
		t.Errorf("uninstall --prefix with no folder: exit %d", code)
	}
}

func TestACheckoutIsInstalledOnlyAfterItsUncoveredTestsPassed(t *testing.T) {
	asked := ""
	refusing := Options{Prefix: AccountPrefix(), Uncovered: func(checkout, commit string) error {
		asked = checkout + " " + commit
		return errors.New("no passed `jst test uncovered`")
	}}
	if err := refusing.uncoveredPassed("/work/jackstay", "abc1234"); err == nil || asked != "/work/jackstay abc1234" {
		t.Fatalf("refused %v after asking %q", err, asked)
	}
	// Another prefix holds a checkout's commit as long as the account's does: it needs the record too.
	asked = ""
	elsewhere := refusing
	elsewhere.Prefix = filepath.Join(t.TempDir(), "elsewhere")
	if err := elsewhere.uncoveredPassed("/work/jackstay", "abc1234"); err == nil || asked != "/work/jackstay abc1234" {
		t.Fatalf("another prefix: refused %v after asking %q", err, asked)
	}
	accepting := Options{Prefix: AccountPrefix(), Uncovered: func(string, string) error { return nil }}
	if err := accepting.uncoveredPassed("/work/jackstay", "abc1234"); err != nil {
		t.Fatal(err)
	}
	for _, each := range []struct {
		prefix, source, commit string
	}{
		{AccountPrefix(), "release", "abc1234"},
		{AccountPrefix(), "binary /tmp/jst", "abc1234"},
		{AccountPrefix(), "/work/jackstay", "abc1234+changes"},
		{filepath.Join(t.TempDir(), "trial"), "/work/jackstay", "abc1234+changes"},
	} {
		asked = ""
		trial := refusing
		trial.Prefix = each.prefix
		if err := trial.uncoveredPassed(each.source, each.commit); err != nil || asked != "" {
			t.Errorf("%+v: %v (asked %q)", each, err, asked)
		}
	}
}
