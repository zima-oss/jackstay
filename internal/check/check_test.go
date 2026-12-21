package check

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/version"
)

func TestCheck(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	folder := t.TempDir()
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(folder, "jackstay.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(args ...string) (string, string, int) {
		var out, errs bytes.Buffer
		code := run(args, nil, &out, &errs)
		return out.String(), errs.String(), code
	}
	if _, errs, code := call(folder); code != 2 || !strings.Contains(errs, "no jackstay.json") {
		t.Errorf("no file: %q %d", errs, code)
	}
	write(`{"jackstay_schema": 2, "procs": {"default_minutes": 50, "max_minutes": 10}, "ids": {"A": {"files": "x.md"}}}`)
	if _, errs, code := call(folder); code != 2 || !strings.Contains(errs, "procs.default_minutes") || !strings.Contains(errs, "ids.A") {
		t.Errorf("every problem named: %q %d", errs, code)
	}
	write(`{"jackstay_schema": 2, "release": {}}`)
	if _, errs, code := call(folder); code != 2 || !strings.Contains(errs, "needs a `changes` section") {
		t.Errorf("release without changes: %q %d", errs, code)
	}
	write(`{"jackstay_schema": 2, "project": "demo", "receipts": {"toolchain": []}, "test": {"scopes": {"full": {"run": ["make"]}, "gate": {"steps": ["slow", "fast"]}},
	  "steps": {"slow": {"run": ["a"], "timeout": 1}, "fast": {"run": ["b"], "timeout": 1}}}}`)
	runs, err := homedir.SharedPath("runs.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []map[string]any{
		{"event": "run", "project": "demo", "step": "slow", "seconds": 100.0, "outcome": "passed"},
		{"event": "run", "project": "demo", "step": "slow", "seconds": 120.0, "outcome": "failed"},
		{"event": "run", "project": "demo", "step": "fast", "seconds": 2.0, "outcome": "passed"},
		{"event": "run", "project": "other", "step": "slow", "seconds": 1.0, "outcome": "passed"},
	} {
		homedir.AppendLine(runs, record)
	}
	out, errs, code := call(folder)
	if code != 0 || !strings.Contains(out, "`test.scopes.full` has no timeout") ||
		!strings.Contains(out, "the step slow (median 110 s) comes before fast (median 2.0 s)") {
		t.Errorf("warnings: %q %q %d", out, errs, code)
	}
	if _, _, code := call(folder, folder); code != 2 {
		t.Error("two folders")
	}
}

// A pin that differs from the installed release is a note; the file stays usable (exit 0).
func TestCheckNotesAPinThatDiffersFromTheInstalledRelease(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	folder := t.TempDir()
	for pin, want := range map[string]string{
		"v0.0.1": "jst check: note: installed " + version.Version + ", pinned v0.0.1: behaviour follows the installed release; " +
			"the pin governs what jst adopt writes",
		"v" + version.Version: "",
	} {
		text := `{"jackstay_schema": 2, "adopt": {"pin": "` + pin + `"}}`
		if err := os.WriteFile(filepath.Join(folder, "jackstay.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errs bytes.Buffer
		if code := run([]string{folder}, nil, &out, &errs); code != 0 {
			t.Fatalf("pin %s: exit %d: %s", pin, code, errs.String())
		}
		if got := strings.Contains(out.String(), "note: installed"); got != (want != "") ||
			want != "" && !strings.Contains(out.String(), want) {
			t.Errorf("pin %s: %q, want note %q", pin, out.String(), want)
		}
	}
}

// A step that reads the default branch without {base}, and without the ref in its cache key, is a
// warning; the file stays usable (exit 0).
func TestCheckWarnsOfAStepThatReadsTheDefaultBranchOutsideItsKey(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	folder := t.TempDir()
	for refs, warned := range map[string]bool{``: true, `, "refs": ["origin/main"]`: false} {
		text := `{"jackstay_schema": 4, "test": {"timeout": 60, "scopes": {"x-changed": {"run": ["git", "diff", "origin/main..."]` + refs + `}}}}`
		if err := os.WriteFile(filepath.Join(folder, "jackstay.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errs bytes.Buffer
		if code := run([]string{folder}, nil, &out, &errs); code != 0 {
			t.Fatalf("refs %q: exit %d: %s", refs, code, errs.String())
		}
		if got := strings.Contains(out.String(), "jst check: warning: `test.scopes.x-changed` reads the default branch"); got != warned {
			t.Errorf("refs %q: %q", refs, out.String())
		}
	}
}

func TestReleaseValidator(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	folder := t.TempDir()
	if err := exec.Command("git", "init", "-q", folder).Run(); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"jackstay.json":  `{"jackstay_schema": 2, "changes": {"dir": "changes", "into": "CHANGELOG.md", "heading": "## {version}"}}`,
		"changes/fix.md": "---\n{\"card\": \"APP-1\"}\n---\nFixed it\n",
	}
	for name, text := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, errs bytes.Buffer
	if code := run([]string{folder}, nil, &out, &errs); code != 2 || !strings.Contains(errs.String(), "changes/fix.md") {
		t.Errorf("an invalid entry: %q %q %d", out.String(), errs.String(), code)
	}
	if err := os.WriteFile(filepath.Join(folder, "changes/fix.md"), []byte("Fixed it\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errs.Reset()
	if code := run([]string{folder}, nil, &out, &errs); code != 0 {
		t.Errorf("a valid entry: %q %d", errs.String(), code)
	}
}

// --effective prints the file with its extends applied, and with --origins where each value came
// from; --preset prints a preset's text, and list names them.
func TestCheckEffectiveAndPreset(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	folder := t.TempDir()
	for name, text := range map[string]string{
		"jackstay.json": `{"jackstay_schema": 5, "extends": ["jackstay:os/macos@1", "base.json"], "brief": {"max_age_hours": 2}}`,
		"base.json":     `{"brief": {"max_age_hours": 9}, "paths": {"classes": {"dist": "disposable"}}}`,
	} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(args ...string) (string, string, int) {
		var out, errs bytes.Buffer
		code := run(args, nil, &out, &errs)
		return out.String(), errs.String(), code
	}
	out, errs, code := call("--effective", folder)
	want := `{
  "brief": {
    "max_age_hours": 2
  },
  "extends": [
    "jackstay:os/macos@1",
    "base.json"
  ],
  "jackstay_schema": 5,
  "paths": {
    "classes": {
      ".DS_Store": "disposable",
      "dist": "disposable"
    }
  }
}
`
	if code != 0 || out != want {
		t.Errorf("--effective: %d %q\n%s", code, errs, out)
	}
	out, errs, code = call("--effective", "--origins", folder)
	want = "brief.max_age_hours      jackstay.json\n" +
		"extends                  jackstay.json\n" +
		"jackstay_schema          jackstay.json\n" +
		"paths.classes..DS_Store  jackstay:os/macos@1\n" +
		"paths.classes.dist       base.json\n"
	if code != 0 || out != want {
		t.Errorf("--effective --origins: %d %q\n%s", code, errs, out)
	}
	if _, errs, code := call("--origins", folder); code != 2 || !strings.Contains(errs, "usage:") {
		t.Errorf("--origins alone: %d %q", code, errs)
	}
	if err := os.WriteFile(filepath.Join(folder, "base.json"), []byte(`{"paths": {"classes": {"*": "disposable"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := call("--effective", folder); code != 2 || !strings.Contains(errs, "would match nearly every name") {
		t.Errorf("--effective of an unusable file: %d %q", code, errs)
	}
	if out, _, code := call("--preset", "list"); code != 0 || !strings.Contains(out, "jackstay:build/node@1\n") ||
		!strings.Contains(out, "jackstay:legacy@1\n") {
		t.Errorf("--preset list: %d %q", code, out)
	}
	for _, name := range []string{"build/node@1", "jackstay:build/node@1"} {
		if out, _, code := call("--preset", name); code != 0 || out != "{\"paths\": {\"classes\": {\n    \"node_modules\": \"disposable\"\n}}}\n" {
			t.Errorf("--preset %s: %d %q", name, code, out)
		}
	}
	if _, errs, code := call("--preset", "build/cobol@1"); code != 2 || !strings.Contains(errs, "no preset jackstay:build/cobol@1") {
		t.Errorf("an unknown preset: %d %q", code, errs)
	}
}

// `guard.output` is usable at schema 6 and said to be experimental; at 5 it is refused naming 0.8.0.
func TestCheckSaysOutputShorteningIsExperimental(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	folder := t.TempDir()
	for schema, want := range map[string]string{
		"6": "jst check: note: `guard.output` is experimental: output shortening is on (rewrite, 4 KiB)",
		"5": "`guard.output` need `\"jackstay_schema\": 6` (jackstay 0.8.0 or later",
	} {
		text := `{"jackstay_schema": ` + schema + `, "guard": {"output": {"mode": "rewrite", "limit_kb": 4}}}`
		if err := os.WriteFile(filepath.Join(folder, "jackstay.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errs bytes.Buffer
		code := run([]string{folder}, nil, &out, &errs)
		if !strings.Contains(out.String()+errs.String(), want) || (code == 0) != (schema == "6") {
			t.Errorf("schema %s: exit %d, %q %q", schema, code, out.String(), errs.String())
		}
	}
}
