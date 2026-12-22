package guard

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The hint rows (issue #79), fed through the hook as Claude Code calls it.

var hintNames = []string{hintSleep, hintPollLoop, hintTestRunner, hintGhWatch}

var toldRule = regexp.MustCompile(`\[([a-z-]+)\]`)

// hintsThroughHook runs the hook on a Bash call and gives the hint rows it warned of, and whether
// it refused the call.
func hintsThroughHook(t *testing.T, command, folder string) ([]string, bool) {
	t.Helper()
	out, _ := runHook(t, t.TempDir(), bashCall(command, folder), "")
	specific, _ := out["hookSpecificOutput"].(map[string]any)
	context, _ := specific["additionalContext"].(string)
	reason, _ := specific["permissionDecisionReason"].(string)
	var found []string
	for _, match := range toldRule.FindAllStringSubmatch(context, -1) {
		if slices.Contains(hintNames, match[1]) && !slices.Contains(found, match[1]) {
			found = append(found, match[1])
		}
	}
	for _, id := range hintNames {
		if strings.Contains(reason, rowOf(id).Why) && !slices.Contains(found, id) {
			found = append(found, id)
		}
	}
	return found, decisionOf(out) == "deny"
}

func TestHintsNameTheJstCommand(t *testing.T) {
	folder := realFolder(t)
	for command, want := range map[string][]string{
		"sleep 30":               {hintSleep},
		"sleep 5 && cat out.log": {hintSleep},
		"timeout 60 sleep 10":    {hintSleep},
		"bash -c 'sleep 3'":      {hintSleep},
		"while ! grep -q ready out.log; do sleep 2; done":                              {hintPollLoop},
		"until test -f done.txt; do sleep 1; done":                                     {hintPollLoop},
		"while true; do jst wait --pid 42 --timeout 5 || true; done":                   {hintPollLoop},
		"while :; do ! jst wait --pid 42 --timeout 5; done":                            {hintPollLoop},
		"while :; do jst wait --line ok --in a.log --timeout 9 2>/dev/null || :; done": {hintPollLoop},
		"go test ./...":                        {hintTestRunner},
		"go test -run TestX ./internal/guard/": {hintTestRunner},
		"go -C sub test ./...":                 {hintTestRunner},
		"swift test --filter Foo.BarTests":     {hintTestRunner},
		"cd Sources && swift test":             {hintTestRunner},
		"pytest -q tests/":                     {hintTestRunner},
		"python3 -m pytest -k slow":            {hintTestRunner},
		"npm test":                             {hintTestRunner},
		"npm run test -- --watch=false":        {hintTestRunner},
		"pnpm test":                            {hintTestRunner},
		"pnpm --filter web vitest run":         {hintTestRunner},
		"npx vitest run":                       {hintTestRunner},
		"vitest run src/":                      {hintTestRunner},
		"xcodebuild -scheme App -destination 'platform=macOS' test": {hintTestRunner},
		"mvn -q clean test":                   {hintTestRunner},
		"./mvnw -pl core test":                {hintTestRunner},
		"gradle test":                         {hintTestRunner},
		"./gradlew :app:test":                 {hintTestRunner},
		"cargo +nightly test":                 {hintTestRunner},
		"dotnet test":                         {hintTestRunner},
		"env CI=1 go test ./...":              {hintTestRunner},
		"go test ./... ; sleep 1":             {hintTestRunner, hintSleep},
		"gh run watch":                        {hintGhWatch},
		"gh run watch 12345 --exit-status":    {hintGhWatch},
		"gh -R owner/repo run watch 12345":    {hintGhWatch},
		"GH_TOKEN=x gh run watch":             {hintGhWatch},
		"command gh run watch":                {hintGhWatch},
		"gh pr checks --watch":                {hintGhWatch},
		"gh pr checks 42 --watch":             {hintGhWatch},
		"gh pr checks --watch --fail-fast 42": {hintGhWatch},
		"gh pr checks --watch=true":           {hintGhWatch},
		"gh --repo o/r pr checks --watch":     {hintGhWatch},
	} {
		got, refused := hintsThroughHook(t, command, folder)
		slices.Sort(got)
		sorted := slices.Sorted(slices.Values(want))
		if !slices.Equal(got, sorted) || refused {
			t.Errorf("%q: warned of %v (refused %v), want %v", command, got, refused, sorted)
		}
	}
}

func TestNoHintForWrappedOrLookalikeCommands(t *testing.T) {
	folder := realFolder(t)
	for _, command := range []string{
		"jst test -- go test ./...",
		"jst test -- swift test --filter Foo",
		"jst bg --for 5 --name s -- sleep 30",
		"jst wait --pid 42 --timeout 30",
		"jackstay test -- pytest",
		"echo 'sleep 5'",
		`echo "go test ./..."`,
		`git commit -m "go test passes; sleep 1"`,
		"grep -rn 'swift test' docs/",
		"gotest ./...",
		"go vet ./...",
		"go build ./cmd/test",
		"go tool test2json",
		"swift build",
		"cargo build --bin test",
		"npm install test",
		"npm run lint",
		"cat pytest.ini",
		"python3 -m pip install pytest",
		"xcodebuild -scheme test build",
		"mvn -pl test package",
		"gradle build -x test",
		"sleep",
		"go test --help",
		"git worktree list",
		"git worktree prune",
		"git worktree add --help",
		"gh run watch --help",
		"gh pr checks --watch -h",
		"gh pr checks 42",
		"gh pr checks --watch=false",
		"gh run view 12345",
		"gh run list --workflow ci.yml",
		"gh pr view 42 --watch",
		"jst bg --for 10 --name w -- gh run watch 12345",
		"jst test -- gh pr checks --watch",
		"echo 'gh run watch'",
		"for f in a b; do echo $f; done",
		"while read -r line; do echo \"$line\"; done < list.txt",
		"until jst wait --line ok --in a.log --timeout 9; do echo again; done",
		"while ! jst wait --pid 42 --timeout 5; do echo again; done",
	} {
		if got, refused := hintsThroughHook(t, command, folder); len(got) != 0 || refused {
			t.Errorf("%q: warned of %v (refused %v)", command, got, refused)
		}
	}
}

// A worktree is the harness's to make and remove: the guard says nothing of a plain
// `git worktree add` or `remove`, also where a file below schema 6 still sets the removed rule
// `git-worktree`; a forced remove of a worktree with changes is refused.
func TestAPlainWorktreeCommandIsNotJudged(t *testing.T) {
	folder := realFolder(t)
	gitIn(t, folder, "init", "-q", "-b", "main")
	write(t, filepath.Join(folder, "a"), "one\n")
	gitIn(t, folder, "add", "a")
	gitIn(t, folder, "commit", "-q", "-m", "one")
	gitIn(t, folder, "worktree", "add", "-q", filepath.Join(folder, "wt"), "-b", "other")
	write(t, filepath.Join(folder, "wt", "a"), "two\n")
	for _, config := range []string{`{"jackstay_schema": 5}`,
		`{"jackstay_schema": 5, "guard": {"rules": {"git-worktree": {"level": "refuse"}}}}`} {
		writeConfig(t, folder, config)
		for command, refused := range map[string]bool{"git worktree add ../x -b x": false, "git worktree remove wt": false,
			"git worktree remove --force wt": true} {
			out, _ := runHook(t, t.TempDir(), bashCall(command, folder), "")
			specific, _ := out["hookSpecificOutput"].(map[string]any)
			context, _ := specific["additionalContext"].(string)
			if (decisionOf(out) == "deny") != refused || context != "" {
				t.Errorf("%s: %q: %v", config, command, out)
			}
		}
	}
}

// A polling loop gives one hint, the loop's, however many sleeps are in it.
func TestASleepInALoopIsTheLoopsHint(t *testing.T) {
	folder := realFolder(t)
	command := "while ! test -f ok; do sleep 1; echo waiting; sleep 2; done"
	settings := Settings{Folder: folder, Home: "/Users/someone", Git: NoGit{}, Deadline: testBudget}
	decision := Decide(command, settings)
	if len(decision.Warned) != 1 || decision.Warned[0].Rule != hintPollLoop ||
		!strings.Contains(decision.Warned[0].Instead, "jst wait --line RE --in FILE") {
		t.Fatalf("%+v", decision.Warned)
	}
}

func TestTheRunnerHintGivesTheCommandToJstTest(t *testing.T) {
	settings := Settings{Folder: realFolder(t), Home: "/Users/someone", Git: NoGit{}, Deadline: testBudget}
	decision := Decide("swift test --filter Foo", settings)
	if len(decision.Warned) != 1 || !strings.Contains(decision.Warned[0].Instead, "`jst test -- swift test --filter Foo`") ||
		!strings.Contains(decision.Warned[0].Instead, "jst test SCOPE") {
		t.Fatalf("%+v", decision.Warned)
	}
}

// Each hint row warns by default, refuses when the project sets refuse, and is silent when off.
func TestEachLevelOfAHintRow(t *testing.T) {
	folder := realFolder(t)
	lines := map[string]string{hintSleep: "sleep 5", hintPollLoop: "until test -f ok; do sleep 1; done",
		hintTestRunner: "go test ./...", hintGhWatch: "gh run watch"}
	for id, line := range lines {
		if got, refused := hintsThroughHook(t, line, folder); !slices.Equal(got, []string{id}) || refused {
			t.Errorf("%s by default: warned of %v, refused %v", id, got, refused)
		}
		for level, refuses := range map[string]bool{"refuse": true, "off": false} {
			writeConfig(t, folder, `{"jackstay_schema": 4, "guard": {"rules": {"`+id+`": {"level": "`+level+`"}}}}`)
			got, refused := hintsThroughHook(t, line, folder)
			if refused != refuses || (level == "off" && len(got) != 0) || (level == "refuse" && !slices.Equal(got, []string{id})) {
				t.Errorf("%s set %s: warned of %v, refused %v", id, level, got, refused)
			}
		}
		writeConfig(t, folder, `{"jackstay_schema": 2}`)
	}
}

// gh-watch names the jst command for what it watches: a workflow run, or a pull request's checks.
func TestTheGhWatchHintNamesTheJstChecksCommand(t *testing.T) {
	settings := Settings{Folder: realFolder(t), Home: "/Users/someone", Git: NoGit{}, Deadline: testBudget}
	for command, want := range map[string]string{
		"gh run watch 12345":      "`jst checks run-wait WORKFLOW [--ref BRANCH|SHA] --timeout S`",
		"gh pr checks 42 --watch": "`jst checks wait [PR] --timeout S`",
	} {
		decision := Decide(command, settings)
		if len(decision.Warned) != 1 || decision.Warned[0].Rule != hintGhWatch || !strings.Contains(decision.Warned[0].Instead, want) {
			t.Errorf("%q: %+v", command, decision.Warned)
		}
	}
}
