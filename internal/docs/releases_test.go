package docs

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/releasenotes"
	"github.com/zima-oss/jackstay/internal/version"
)

// TestTheSourcesVersionHasItsReleasePage: the pull request that sets a version brings the version's
// page in docs/releases and its section of CHANGELOG.md, which release.yml publishes.
func TestTheSourcesVersionHasItsReleasePage(t *testing.T) {
	tag := "v" + version.Version
	if !releasenotes.IsTag(tag) {
		return // release.yml publishes no such version
	}
	if _, err := releasenotes.Compose(repoRoot(t), tag, nil); err != nil {
		t.Errorf("internal/version names %s, which release.yml could not describe: %v", version.Version, err)
	}
}

// releaseHeadings are the headings of a page in docs/releases, in their order.
var releaseHeadings = []*regexp.Regexp{
	regexp.MustCompile(`^## Since rc\.[1-9][0-9]*$`),
	regexp.MustCompile(`^## Highlights$`),
	regexp.MustCompile(`^## Fixed$`),
	regexp.MustCompile(`^## Security$`),
	regexp.MustCompile(`^## Before you upgrade$`),
	regexp.MustCompile(`^## Known problems$`),
}

func TestEveryReleasePageComposes(t *testing.T) {
	root := repoRoot(t)
	changelog, err := os.ReadFile(filepath.Join(root, "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	pages, err := filepath.Glob(filepath.Join(root, "docs/releases/*.md"))
	if err != nil || len(pages) < 11 {
		t.Fatalf("%d release pages, fewer than the 11 written for the first releases (%v)", len(pages), err)
	}
	var tags []string
	for _, page := range pages {
		tags = append(tags, strings.TrimSuffix(filepath.Base(page), ".md"))
	}
	for n, tag := range tags {
		if !releasenotes.IsTag(tag) {
			t.Errorf("%s is named after no release", releasenotes.PagePath(tag))
			continue
		}
		page, err := os.ReadFile(pages[n])
		if err != nil {
			t.Fatal(err)
		}
		// Empty for a release before 0.6.0, and for a candidate once its release has the section.
		section, _ := releasenotes.Section(string(changelog), tag)
		body, err := releasenotes.Body(tag, string(page), section, tags)
		if err != nil {
			t.Error(err)
			continue
		}
		lead, _, _ := strings.Cut(string(page), "\n")
		if !strings.HasPrefix(body, lead+"\n") || strings.HasPrefix(lead, "#") {
			t.Errorf("%s does not start with a lead: %q", releasenotes.PagePath(tag), lead)
		}
		at := 0
		for line := range strings.Lines(string(page)) {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "#") {
				continue
			}
			next := slices.IndexFunc(releaseHeadings[at:], func(heading *regexp.Regexp) bool { return heading.MatchString(line) })
			if next < 0 {
				t.Errorf("%s: %q is not a heading of a release page, or is out of order (docs/design/implementation.md section 6)", releasenotes.PagePath(tag), line)
				continue
			}
			at += next + 1
		}
	}
}
