package sandbox

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An absent file gets the grants and nothing else: whether the sandbox is on stays another file's.
func TestPrepareAnAbsentFile(t *testing.T) {
	made := newPlace(t)
	replacement, change, err := made.scope().Prepare(nil)
	if err != nil || !slices.Equal(change.Added, made.scope().Grants()) || len(change.Removed)+len(change.Kept) != 0 {
		t.Fatalf("%+v %v", change, err)
	}
	if text := string(replacement); strings.Contains(text, "enabled") || !strings.HasPrefix(text, "{\n  \"sandbox\": {\n    \"filesystem\": {\n      \"allowWrite\": [") {
		t.Fatalf("%s", text)
	}
	made.write(made.scope().Local, string(replacement))
	if again, _, err := made.scope().Prepare(replacement); !errors.Is(err, ErrNothingToChange) || string(again) != string(replacement) {
		t.Fatalf("a second time: %v\n%s", err, again)
	}
}

func TestPrepareKeepsEveryOtherKeyInOrder(t *testing.T) {
	made := newPlace(t)
	original := `{
  "permissions": {"allow": ["Bash(ls:*)"]},
  "sandbox": {
    "enabled": false,
    "filesystem": {"denyWrite": ["/unrelated"], "allowWrite": ["/other", "` + made.home + `/**", "` + made.home + `/.all/procs"]},
    "other": 17
  },
  "custom": {"long": 12345678901234567890}
}
`
	made.write(made.scope().Local, original)
	replacement, change, err := made.scope().Prepare([]byte(original))
	if err != nil || !slices.Equal(change.Removed, []string{made.home + "/**"}) || slices.Contains(change.Added, filepath.Join(made.home, ".all", "procs")) ||
		!slices.Contains(change.Added, filepath.Join(made.home, "app", "ids")) {
		t.Fatalf("%+v %v", change, err)
	}
	last := -1
	for _, piece := range []string{`"permissions"`, `"sandbox"`, `"enabled": false`, `"filesystem"`, `"denyWrite"`, `"allowWrite"`, `"/other"`,
		`"other": 17`, `"custom"`, `12345678901234567890`} {
		at := strings.Index(string(replacement), piece)
		if at <= last {
			t.Fatalf("%s out of order in:\n%s", piece, replacement)
		}
		last = at
	}
}

// What the account's and the committed file grant is written to the local file all the same.
func TestPrepareAddsWhatTheLocalFileLacks(t *testing.T) {
	made := newPlace(t)
	grants := made.scope().Grants()
	made.write(made.account, settings(grants, nil))
	made.write(made.scope().Project, settings(grants[:3], nil))
	if _, change, err := made.scope().Prepare(nil); err != nil || !slices.Equal(change.Added, grants) {
		t.Fatalf("%+v %v", change, err)
	}
}

// An entry of a person's that still exposes evidence is named with its file, and stays; a whole
// home in another file is not setup's to remove.
func TestPrepareNamesBroadEntriesItKeeps(t *testing.T) {
	made := newPlace(t)
	made.write(made.account, settings([]string{made.home}, nil))
	local := settings([]string{made.base + "/**"}, nil)
	made.write(made.scope().Local, local)
	_, change, err := made.scope().Prepare([]byte(local))
	if !errors.Is(err, ErrNothingToChange) ||
		!slices.Equal(change.Kept, []string{entryIn(made.home, made.account), entryIn(made.base+"/**", made.scope().Local)}) {
		t.Fatalf("%+v %v", change, err)
	}
}

func TestPrepareRefusesWhatItCannotEdit(t *testing.T) {
	for name, content := range map[string]string{
		"malformed":              `{`,
		"not an object":          `[]`,
		"duplicate keys":         `{"sandbox":{"enabled":false,"enabled":true}}`,
		"sandbox no object":      `{"sandbox":true}`,
		"filesystem no object":   `{"sandbox":{"filesystem":[]}}`,
		"allowWrite no list":     `{"sandbox":{"filesystem":{"allowWrite":"bad"}}}`,
		"allowWrite not strings": `{"sandbox":{"filesystem":{"allowWrite":[1]}}}`,
		"denyWrite no list":      `{"sandbox":{"filesystem":{"denyWrite":"bad"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if replacement, _, err := newPlace(t).scope().Prepare([]byte(content)); err == nil || errors.Is(err, ErrNothingToChange) {
				t.Fatalf("accepted: %s", replacement)
			}
		})
	}
}
