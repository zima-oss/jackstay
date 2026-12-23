package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/sandbox"
)

// sandboxDiff shows only the changed allowWrite entries, so unrelated settings and possible
// private values are not copied into terminal logs or the JSON plan.
func sandboxDiff(path string, change sandbox.Change) string {
	var diff strings.Builder
	fmt.Fprintf(&diff, "  --- %s\n  +++ %s\n  @@ sandbox.filesystem.allowWrite @@\n", path, path)
	for _, entry := range change.Removed {
		fmt.Fprintf(&diff, "  -%s\n", strconv.Quote(entry))
	}
	for _, entry := range change.Added {
		fmt.Fprintf(&diff, "  +%s\n", strconv.Quote(entry))
	}
	return diff.String()
}

// gitTimeout bounds each question setup asks git.
const gitTimeout = 10 * time.Second

// excludeLine is the line of the clone's info/exclude that hides the local settings from git.
const excludeLine = "/" + sandbox.LocalSettings

// planExclude is the change of the clone's info/exclude that keeps the checkout clean once setup has
// written the project's local settings: nil when git ignores that file already. A file git tracks is
// refused: a commit would publish one machine's paths.
func planExclude(clone clonestate.Clone) (*fileEdit, error) {
	tracked, err := askGit(clone, "ls-files", "--", sandbox.LocalSettings)
	if err != nil {
		return nil, err
	}
	if tracked != "" {
		return nil, fmt.Errorf("git tracks %s, and the entries are paths of this machine that a commit would publish: "+
			"stop tracking it first (`git rm --cached %s`, and commit)", sandbox.LocalSettings, sandbox.LocalSettings)
	}
	if ignored, err := gitIgnores(clone); ignored || err != nil {
		return nil, err
	}
	edit := fileEdit{path: filepath.Join(clone.Common, "info", "exclude")}
	if edit.original, edit.mode, err = readProfile(edit.path); err != nil {
		return nil, err
	}
	text := string(edit.original)
	if slices.Contains(strings.Split(text, "\n"), excludeLine) {
		return nil, stillListed(clone)
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	edit.replacement = []byte(text + excludeLine + "\n")
	return &edit, nil
}

// askGit is what git says in the clone's main checkout.
func askGit(clone clonestate.Clone, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	out, err := gitcli.Git{Dir: clone.Main()}.Run(ctx, args...)
	return string(out), err
}

// gitIgnores says git ignores the local settings.
func gitIgnores(clone clonestate.Clone) (bool, error) {
	_, err := askGit(clone, "check-ignore", "-q", "--", sandbox.LocalSettings)
	var exit *gitcli.ExitError
	if errors.As(err, &exit) && exit.Code == 1 {
		return false, nil
	}
	return err == nil, err
}

// stillListed is the refusal when the line in info/exclude does not make git ignore the local
// settings: it names the rule that wins over it.
func stillListed(clone clonestate.Clone) error {
	said, _ := askGit(clone, "check-ignore", "-v", "--", sandbox.LocalSettings)
	rule, _, _ := strings.Cut(strings.TrimSpace(said), "\t")
	if rule == "" {
		rule = "a rule git does not name"
	}
	return fmt.Errorf("git would still list %s, whose entries are paths of this machine: the ignore rule %s wins over %s in the clone's "+
		"info/exclude; change that rule so that git ignores the file", sandbox.LocalSettings, rule, excludeLine)
}

// applySandbox hides the local settings from git where nothing does yet and asks git whether it
// worked, makes the grants, adds the clone to the project's known ones, and writes the settings
// last. When it fails, the line added to info/exclude is taken back. The new settings are staged, and
// the old ones kept, in the clone's .git/info, never beside the file, where git would list them.
func applySandbox(item SetupItem) (backup string, err error) {
	info := filepath.Join(item.clone.Common, "info")
	if err := os.MkdirAll(info, 0o750); err != nil {
		return "", err
	}
	if item.exclude != nil {
		if _, err := replaceFile(*item.exclude, "", info); err != nil {
			return "", err
		}
		defer func() {
			if err == nil {
				return
			}
			back := *item.exclude
			back.original, back.replacement = back.replacement, back.original
			if _, undoErr := replaceFile(back, "", info); undoErr != nil {
				err = fmt.Errorf("%w; and %s could not be taken back out of %s: %w", err, excludeLine, back.path, undoErr)
			}
		}()
	}
	if ignored, err := gitIgnores(item.clone); err != nil {
		return "", err
	} else if !ignored {
		return "", stillListed(item.clone)
	}
	if err := makeGrants(item.grants); err != nil {
		return "", err
	}
	if _, err := clonestate.Remember(item.stateHome, item.clone.Marker, item.clone.Common); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(item.Path), 0o750); err != nil {
		return "", err
	}
	return replaceFile(item.edit, info, info)
}

// makeGrants makes each grant before the settings name it (a folder, or the lock and its holder
// note as empty files),
// so a sandbox that binds paths finds them in place.
func makeGrants(grants []string) error {
	for _, grant := range grants {
		if strings.HasSuffix(grant, ".lock") || strings.HasSuffix(grant, ".holder") || filepath.Base(grant) == clonestate.ListName {
			if err := os.MkdirAll(filepath.Dir(grant), 0o700); err != nil {
				return err
			}
			file, err := os.OpenFile(grant, os.O_RDWR|os.O_CREATE, 0o600) // #nosec G304 -- jackstay's own lock under its home
			if err != nil {
				return err
			}
			if err := file.Close(); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(grant, 0o700); err != nil {
			return err
		}
	}
	return nil
}
