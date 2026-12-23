// Package releasenotes composes the description of a jackstay release on GitHub
// (docs/design/implementation.md section 6): the version's page in docs/releases, its section of
// CHANGELOG.md folded under "All changes", and links to the install guide and to what changed since
// the version before. Adopters' `jst release notes` (internal/release) renders entries instead.
package releasenotes

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/mod/semver"

	"github.com/zima-oss/jackstay/internal/changes"
)

const (
	repository = "https://github.com/zima-oss/jackstay"
	changelog  = "CHANGELOG.md"
	// bodyLimit is the most characters GitHub takes as a release's description.
	bodyLimit = 125_000
)

var versionTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$`)

// IsTag says whether a text is a release's tag, vX.Y.Z, or a candidate's, vX.Y.Z-rc.N.
func IsTag(tag string) bool { return versionTag.MatchString(tag) && semver.IsValid(tag) }

// PagePath is the hand-written page of a tag, relative to the repository's root.
func PagePath(tag string) string { return "docs/releases/" + tag + ".md" }

// Compose is the description of the release of tag, from the files of the repository at root;
// published are the tags that have a release already.
func Compose(root, tag string, published []string) (string, error) {
	if !IsTag(tag) {
		return "", fmt.Errorf("%s is neither vX.Y.Z nor vX.Y.Z-rc.N", tag)
	}
	page, err := os.ReadFile(filepath.Join(root, PagePath(tag)))
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s has no page %s: write it (docs/design/implementation.md section 6)", tag, PagePath(tag))
	}
	if err != nil {
		return "", err
	}
	text, err := os.ReadFile(filepath.Join(root, changelog))
	if err != nil {
		return "", err
	}
	section, err := Section(string(text), tag)
	if err != nil {
		return "", err
	}
	return Body(tag, string(page), section, published)
}

// Section is what CHANGELOG.md says of a tag, without the heading: a release's own section, or
// Unreleased for a candidate.
func Section(text, tag string) (string, error) {
	template, version := "## {version} — {date}", strings.TrimPrefix(tag, "v")
	if semver.Prerelease(tag) != "" {
		template, version = "## {version}", "Unreleased"
	}
	heading := changes.VersionHeading(text, template, version)
	if heading == "" {
		return "", fmt.Errorf("%s has no section %q for %s", changelog, changes.Heading(template, version, "DATE"), tag)
	}
	_, section, _ := strings.Cut("\n"+text, "\n"+heading)
	section, _, _ = strings.Cut(section, "\n## ")
	section = strings.TrimSpace(section)
	if section == "" {
		return "", fmt.Errorf("the section %q of %s is empty", heading, changelog)
	}
	return section, nil
}

// Body is the description made of a page and a changelog section; an empty section leaves that
// part out. One over GitHub's limit links to the changelog instead of holding the section.
func Body(tag, page, section string, published []string) (string, error) {
	if strings.TrimSpace(page) == "" {
		return "", fmt.Errorf("%s is empty", PagePath(tag))
	}
	blob := repository + "/blob/" + tag + "/"
	links := "[Install guide](" + blob + "docs/guide/install.md)"
	if before := previous(tag, published); before != "" {
		links += " · [Compare with " + before + "](" + repository + "/compare/" + before + "..." + tag + ")"
	}
	start := strings.TrimSpace(render(page, blob, PagePath(tag))) + "\n"
	end := "\n---\n\n" + links + "\n"
	body := start + end
	if section != "" {
		body = start + "\n<details>\n<summary><b>All changes</b></summary>\n\n" +
			render(section, blob, changelog) + "\n\n</details>\n" + end
		if utf8.RuneCountInString(body) > bodyLimit {
			body = start + "\nAll changes: [" + changelog + "](" + blob + changelog + ")\n" + end
		}
	}
	if length := utf8.RuneCountInString(body); length > bodyLimit {
		return "", fmt.Errorf("the description of %s is %d characters; GitHub takes %d", tag, length, bodyLimit)
	}
	return body, nil
}

// previous is the published version a tag is compared with: for a candidate the candidate before it
// of the same version, else the release before it; for a release, the release before it.
func previous(tag string, published []string) string {
	core := func(version string) string { return strings.TrimSuffix(version, semver.Prerelease(version)) }
	release, candidate := "", ""
	for _, other := range published {
		switch {
		case !IsTag(other) || semver.Compare(other, tag) >= 0:
		case semver.Prerelease(other) == "":
			if release == "" || semver.Compare(other, release) > 0 {
				release = other
			}
		case semver.Prerelease(tag) != "" && core(other) == core(tag):
			if candidate == "" || semver.Compare(other, candidate) > 0 {
				candidate = other
			}
		}
	}
	if candidate != "" {
		return candidate
	}
	return release
}

var (
	// ownLine is a line that starts a block of its own: a heading, a list item, a table row, a quote.
	ownLine = regexp.MustCompile(`^\s*(#{1,6} |[-*+] |[0-9]+[.)] |\||>)`)
	// closedLine is a line the next one never continues: a heading or a table row.
	closedLine = regexp.MustCompile(`^\s*(#{1,6} |\|)`)
	listItem   = regexp.MustCompile(`^\s*([-*+]|[0-9]+[.)]) `)
	fenceStart = regexp.MustCompile("^\\s*(```+|~~~+)")
	// spanOrLink is a code span, whose text stays as it is, or the start of a link's address.
	spanOrLink = regexp.MustCompile("`+[^`]+`+|\\]\\([^)\\s]+")
	// withScheme is an address that names its scheme: it leads outside the repository.
	withScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

// render is a file's Markdown as a release's description shows it well: a wrapped paragraph or list
// item on one line (GitHub shows each line end of a description as a break), and the links
// relative to the file leading to it at the tag, under blob. Code stays as written.
func render(text, blob, file string) string {
	var lines []string
	paragraph := false // the last line is prose, which the next may continue
	flush := func() {
		if paragraph {
			lines[len(lines)-1] = absoluteLinks(lines[len(lines)-1], blob, file)
		}
		paragraph = false
	}
	fence, inList, afterBlank := "", false, true
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch opened := fenceStart.FindStringSubmatch(line); {
		case fence != "":
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
			lines = append(lines, line)
		case opened != nil:
			flush()
			fence = opened[1]
			lines = append(lines, line)
		case trimmed == "":
			flush()
			lines = append(lines, "")
		case strings.HasPrefix(line, "    ") && !inList && afterBlank:
			lines = append(lines, line) // an indented code block
			continue                    // afterBlank stays: the next indented line is of the block too
		case paragraph && !ownLine.MatchString(line):
			lines[len(lines)-1] += " " + trimmed
		default:
			flush()
			inList = listItem.MatchString(line) || inList && strings.HasPrefix(line, " ")
			lines = append(lines, strings.TrimRight(line, " \t"))
			paragraph = true
			if closedLine.MatchString(line) {
				flush()
			}
		}
		afterBlank = trimmed == ""
	}
	flush()
	return strings.Join(lines, "\n")
}

// absoluteLinks makes the relative links in one line of a file lead to what they name under blob,
// and its #anchor links to the file itself.
func absoluteLinks(line, blob, file string) string {
	return spanOrLink.ReplaceAllStringFunc(line, func(found string) string {
		target, isLink := strings.CutPrefix(found, "](")
		switch {
		case !isLink || withScheme.MatchString(target):
			return found
		case strings.HasPrefix(target, "#"):
			return "](" + blob + file + target
		}
		return "](" + blob + path.Join(path.Dir(file), target)
	})
}

// Main is `go run ./cmd/jst-release-notes TAG`, in the repository's root with the published tags on
// standard input, one a line: exit 0 and the description on standard output; 1 there is none to
// publish (the reason is named); 2 a bad request.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: jst-release-notes TAG < PUBLISHED-TAGS (in the repository's root)")
		return 2
	}
	published, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintln(stderr, "jst-release-notes:", err)
		return 2
	}
	body, err := Compose(".", args[0], strings.Fields(string(published)))
	if err != nil {
		fmt.Fprintln(stderr, "jst-release-notes:", err)
		return 1
	}
	if _, err := io.WriteString(stdout, body); err != nil {
		fmt.Fprintln(stderr, "jst-release-notes:", err)
		return 1
	}
	return 0
}
