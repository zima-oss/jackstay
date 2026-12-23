//go:build integration

package releasescript

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// notes is a description with what JSON must escape.
const notes = "A \"small\" release.\n\n- `a\\b` · é\n"

func request(t *testing.T, tag, description string) (map[string]any, error) {
	t.Helper()
	script, err := filepath.Abs("../../.github/scripts/release-request.sh")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(file, []byte(description), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("bash", script, tag, file).Output()
	if err != nil {
		return nil, err
	}
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("%s: not JSON: %v\n%s", tag, err, output)
	}
	return body, nil
}

func TestACandidateIsAPrereleaseNeverLatest(t *testing.T) {
	body, err := request(t, "v0.8.0-rc.1", notes)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"tag_name": "v0.8.0-rc.1", "name": "v0.8.0-rc.1", "body": notes, "draft": true,
		"prerelease": true, "make_latest": "false"}
	if !maps.Equal(body, want) {
		t.Errorf("the candidate's request is %v, want %v", body, want)
	}
}

// A release's request leaves the latest release to GitHub's own rule.
func TestAReleaseIsADraftWithItsNotes(t *testing.T) {
	body, err := request(t, "v0.8.0", notes)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"tag_name": "v0.8.0", "name": "v0.8.0", "body": notes, "draft": true}
	if !maps.Equal(body, want) {
		t.Errorf("the release's request is %v, want %v", body, want)
	}
}

func TestATextThatIsNoVersionTagMakesNoRequest(t *testing.T) {
	if body, err := request(t, "main", notes); err == nil {
		t.Errorf("main made a request: %v", body)
	}
}

func TestNoRequestIsMadeWithoutADescription(t *testing.T) {
	for _, description := range []string{"", " \n\n"} {
		if body, err := request(t, "v0.8.0", description); err == nil {
			t.Errorf("the description %q made a request: %v", description, body)
		}
	}
}

// The description is composed before anything is built, and the published release is asked for it.
func TestTheWorkflowComposesTheDescriptionBeforeTheBuild(t *testing.T) {
	content, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	position := -1
	for _, want := range []string{
		"uses: actions/setup-go@",
		`go run ./cmd/jst-release-notes "$TAG" < "$RUNNER_TEMP/published-tags" > "$RUNNER_TEMP/release-notes.md"`,
		"go run github.com/goreleaser/goreleaser/",
		`.github/scripts/release-request.sh "$TAG" "$RUNNER_TEMP/release-notes.md"`,
		"-F draft=false",
		`--jq '.body // "" | test("\\S")')" = true ]`,
	} {
		at := strings.Index(string(content), want)
		if at < 0 {
			t.Errorf("release.yml lacks %q", want)
		} else if at < position {
			t.Errorf("release.yml has %q too early", want)
		}
		position = max(position, at)
	}
}

// The workflow creates the draft from the script's request, says whether it is a prerelease, and
// the pages job runs only for a release.
func TestTheWorkflowUsesTheRequestAndSkipsTheSiteForACandidate(t *testing.T) {
	content, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, want := range []string{
		`.github/scripts/release-request.sh "$TAG" "$RUNNER_TEMP/release-notes.md" > "$request"`,
		`gh api --method POST "repos/$REPOSITORY/releases" --input "$request" --jq .id`,
		`echo "prerelease=$prerelease" >> "$GITHUB_OUTPUT"`,
		"prerelease: ${{ steps.publish.outputs.prerelease }}",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("release.yml lacks %q", want)
		}
	}
	if strings.Contains(text, "-F draft=true") {
		t.Error("release.yml still creates the draft with fields of its own, not the script's request")
	}
	_, pages, found := strings.Cut(text, "\n  pages:\n")
	if !found {
		t.Fatal("release.yml has no pages job")
	}
	lines := strings.Split(pages, "\n")
	condition := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "    if: ") })
	if condition < 0 || !strings.Contains(lines[condition], "needs.release.outputs.prerelease == 'false'") {
		t.Errorf("the pages job does not run for releases only: %q", pages)
	}
}
