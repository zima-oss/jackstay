package releasenotes

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

const testChangelog = `# Changelog

## Unreleased

### Added

- Something new, wrapped
  over two lines.

## 0.9.0 — 2026-03-02

### Fixed

- A fix.

## 0.8.0 — 2026-02-01

## 0.7.0 — 2026-01-01

- The first.
`

// checkout is a folder with the changelog above and the pages given, by tag.
func checkout(t *testing.T, pages map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs/releases"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "CHANGELOG.md"), []byte(testChangelog), 0o600); err != nil {
		t.Fatal(err)
	}
	for tag, page := range pages {
		if err := os.WriteFile(filepath.Join(root, PagePath(tag)), []byte(page), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestAReleaseHasItsPageItsSectionAndItsLinks(t *testing.T) {
	root := checkout(t, map[string]string{"v0.9.0": "A small release.\n\n## Fixed\n\n- A fix.\n"})
	got, err := Compose(root, "v0.9.0", []string{"v0.9.0-rc.1", "v0.7.0", "v0.8.0"})
	if err != nil {
		t.Fatal(err)
	}
	want := `A small release.

## Fixed

- A fix.

<details>
<summary><b>All changes</b></summary>

### Fixed

- A fix.

</details>

---

[Install guide](https://github.com/zima-oss/jackstay/blob/v0.9.0/docs/guide/install.md) · [Compare with v0.8.0](https://github.com/zima-oss/jackstay/compare/v0.8.0...v0.9.0)
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestACandidateTakesTheUnreleasedSection(t *testing.T) {
	root := checkout(t, map[string]string{"v0.10.0-rc.2": "The second candidate."})
	got, err := Compose(root, "v0.10.0-rc.2", []string{"v0.10.0-rc.1", "v0.9.0"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"The second candidate.\n\n<details>",
		"### Added\n\n- Something new, wrapped over two lines.\n\n</details>",
		"/compare/v0.10.0-rc.1...v0.10.0-rc.2)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "A fix.") {
		t.Errorf("a released version's section is in the candidate's description:\n%s", got)
	}
}

func TestWhatIsMissingIsNamed(t *testing.T) {
	root := checkout(t, map[string]string{"v0.9.0": " \n\n", "v0.8.0": "A page.", "v0.6.0": "A page.", "v1.0.0-beta.1": "A page."})
	for tag, want := range map[string]string{
		"v0.7.0":        "v0.7.0 has no page docs/releases/v0.7.0.md",
		"v0.9.0":        "docs/releases/v0.9.0.md is empty",
		"v0.8.0":        `the section "## 0.8.0 — 2026-02-01" of CHANGELOG.md is empty`,
		"v0.6.0":        `CHANGELOG.md has no section "## 0.6.0 — DATE"`,
		"v1.0.0-beta.1": "v1.0.0-beta.1 is neither vX.Y.Z nor vX.Y.Z-rc.N",
	} {
		body, err := Compose(root, tag, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %q and error %v, want an error with %q", tag, body, err, want)
		}
	}
	if _, err := Section("# Changelog\n\n## 0.1.0 — 2026-01-01\n\n- One.\n", "v0.2.0-rc.1"); err == nil ||
		!strings.Contains(err.Error(), `no section "## Unreleased"`) {
		t.Errorf("a candidate without an Unreleased section: %v", err)
	}
}

func TestRender(t *testing.T) {
	const blob = "https://github.com/zima-oss/jackstay/blob/v0.9.0/"
	for name, test := range map[string]struct{ text, want string }{
		"a wrapped paragraph":                               {"One\ntwo\nthree.\n\nFour.", "One two three.\n\nFour."},
		"a wrapped line that starts with an issue's number": {"- Fixed\n  #12 at last.", "- Fixed #12 at last."},
		"nested lists": {
			"1. One\n   more\n   - inner\n     more\n   - next\n2. Two\n\n   its second paragraph,\n   wrapped",
			"1. One more\n   - inner more\n   - next\n2. Two\n\n   its second paragraph, wrapped"},
		"a heading, then prose": {"### Added\nText\nmore\n### Fixed", "### Added\nText more\n### Fixed"},
		"a table": {
			"Before\n| a | [b](docs/b.md) |\n|---|---|\n| c | d |\nAfter\nmore",
			"Before\n| a | [b](" + blob + "docs/b.md) |\n|---|---|\n| c | d |\nAfter more"},
		"a fenced block": {
			"- Run\n  this:\n  ```text\n  one\n  [two](three.md)\n\n  ```\n  then\n  that",
			"- Run this:\n  ```text\n  one\n  [two](three.md)\n\n  ```\n  then that"},
		"an indented block": {"Run:\n\n    one\n    [two](three.md)\n\nThen\nthat", "Run:\n\n    one\n    [two](three.md)\n\nThen that"},
		"links": {
			"[a](docs/a.md#part), [b](#upgrading), [`c`](./c.md)\nand [d](https://example.invalid/d), [e](mailto:e@example.invalid)",
			"[a](" + blob + "docs/a.md#part), [b](" + blob + "CHANGELOG.md#upgrading), [`c`](" + blob + "c.md) and " +
				"[d](https://example.invalid/d), [e](mailto:e@example.invalid)"},
		"code spans": {"`[a](b.md)` and ``x ` y``, `{\"kept\":\n[...]}`", "`[a](b.md)` and ``x ` y``, `{\"kept\": [...]}`"},
	} {
		if got := render(test.text, blob, changelog); got != test.want {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, test.want)
		}
	}
}

func TestAPagesLinksAreRelativeToThePage(t *testing.T) {
	got, err := Body("v0.9.0", "See the\n[guide](../guide/install.md) and [below](#fixed).", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	const blob = "https://github.com/zima-oss/jackstay/blob/v0.9.0/"
	want := "See the [guide](" + blob + "docs/guide/install.md) and [below](" + blob + "docs/releases/v0.9.0.md#fixed).\n" +
		"\n---\n\n[Install guide](" + blob + "docs/guide/install.md)\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestABodyOverTheLimitLinksToTheChangelog(t *testing.T) {
	length := func(section string) (int, string) {
		body, err := Body("v0.9.0", "A page.", section, nil)
		if err != nil {
			t.Fatal(err)
		}
		return utf8.RuneCountInString(body), body
	}
	around, _ := length("x")
	// The limit counts characters, not bytes.
	fits := strings.Repeat("é", bodyLimit-around+1)
	if count, body := length(fits); count != bodyLimit || !strings.Contains(body, "<details>") {
		t.Errorf("a body of the limit's %d characters is cut: %d", bodyLimit, count)
	}
	_, body := length(fits + "é")
	if strings.Contains(body, "<details>") || !strings.Contains(body, "A page.\n\nAll changes: [CHANGELOG.md](https://github.com/zima-oss/jackstay/blob/v0.9.0/CHANGELOG.md)\n\n---\n") {
		t.Errorf("a body over the limit does not link to the changelog instead:\n%.300s", body)
	}
	if _, err := Body("v0.9.0", fits+strings.Repeat("é", around), "", nil); err == nil {
		t.Error("a page over the limit by itself was composed")
	}
}

func TestPrevious(t *testing.T) {
	published := []string{"v0.10.0", "v0.9.0", "v0.9.1", "v0.11.0-rc.1", "v0.11.0-rc.10", "v0.11.0-rc.2", "v0.10.0-rc.1", "nightly"}
	for tag, want := range map[string]string{
		"v0.11.0-rc.11": "v0.11.0-rc.10",
		"v0.11.0-rc.3":  "v0.11.0-rc.2",
		"v0.11.0-rc.1":  "v0.10.0",
		"v0.11.0":       "v0.10.0",
		"v0.12.0-rc.1":  "v0.10.0",
		"v0.9.2":        "v0.9.1",
		"v0.9.0":        "",
	} {
		if got := previous(tag, published); got != want {
			t.Errorf("%s is compared with %q, want %q", tag, got, want)
		}
	}
}

func TestTheCommandPrintsTheDescriptionOrWhyThereIsNone(t *testing.T) {
	t.Chdir(checkout(t, map[string]string{"v0.9.0": "A small release."}))
	var stdout, stderr strings.Builder
	if code := Main([]string{"v0.9.0"}, strings.NewReader("v0.8.0\nv0.7.0\n"), &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "Compare with v0.8.0") || stderr.Len() > 0 {
		t.Errorf("exit %d, output %q, errors %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := Main([]string{"v0.7.0"}, strings.NewReader(""), &stdout, &stderr); code != 1 || stdout.Len() > 0 ||
		!strings.Contains(stderr.String(), "v0.7.0 has no page") {
		t.Errorf("without a page: exit %d, output %q, errors %q", code, stdout.String(), stderr.String())
	}
	if code := Main(nil, strings.NewReader(""), &stdout, &stderr); code != 2 {
		t.Errorf("without a tag: exit %d", code)
	}
}

// fullDisk is an output that takes nothing.
type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("no space left") }

func TestADescriptionNotWrittenIsAnError(t *testing.T) {
	t.Chdir(checkout(t, map[string]string{"v0.9.0": "A small release."}))
	var stderr strings.Builder
	if code := Main([]string{"v0.9.0"}, strings.NewReader(""), fullDisk{}, &stderr); code != 1 || !strings.Contains(stderr.String(), "no space left") {
		t.Errorf("exit %d, errors %q", code, stderr.String())
	}
}
