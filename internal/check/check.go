// Package check is `jst check [DIR]`: is the project's jackstay.json usable? For a project's own gate
// (docs/design/implementation.md section 3.2; docs/design/testing.md for the `test` warnings). Exit 0 when the whole file is usable, with warnings about the `test`
// section; 2 naming every problem of every section, or when there is no file.
package check

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/zima-oss/jackstay/internal/changes"
	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/remote"
	"github.com/zima-oss/jackstay/internal/review"
	scopes "github.com/zima-oss/jackstay/internal/testing"
	"github.com/zima-oss/jackstay/internal/version"

	// Its init also installs the release rules into changes.Check.
	"github.com/zima-oss/jackstay/internal/release"
)

// A step measured above dearSeconds should not come before one below cheapSeconds.
const (
	cheapSeconds = 10.0
	dearSeconds  = 60.0
)

func init() {
	cli.Register(cli.Command{Name: "check", Summary: "is this project's jackstay.json usable?", Usage: help, Run: run})
}

const usage = "usage: jst check [--effective [--origins]] [DIR] | jst check --preset NAME|list"

func run(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "--preset" {
		if len(args) != 2 {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		return preset(args[len(args)-1], stdout, stderr)
	}
	effective, origins := false, false
	var rest []string
	for _, arg := range args {
		switch {
		case arg == "--effective":
			effective = true
		case arg == "--origins":
			origins = true
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintln(stderr, usage)
			return 2
		default:
			rest = append(rest, arg)
		}
	}
	if len(rest) > 1 || origins && !effective {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	start := ""
	if len(rest) == 1 {
		start = rest[0]
	}
	if start == "" {
		start = "."
	}
	start, err := filepath.Abs(start)
	if err != nil {
		fmt.Fprintf(stderr, "jst check: %v\n", err)
		return 2
	}
	root, path := config.Find(start)
	if path == "" {
		fmt.Fprintf(stderr, "jst check: no %s at or above %s\n", config.Name, start)
		return 2
	}
	_, loaded, err := config.Load(start, nil)
	if err != nil {
		fmt.Fprintf(stderr, "jst check: %v\n", err)
		return 2
	}
	if problems := ConfigProblems(loaded); len(problems) > 0 {
		for _, problem := range problems {
			fmt.Fprintf(stderr, "jst check: %s\n", problem)
		}
		return 2
	}
	if effective {
		return printEffective(path, origins, stdout, stderr)
	}
	if loaded.Section("changes") != nil {
		// The release rules installed by internal/release also validate the tree's entries.
		if code := releaseRules(start, stderr); code != 0 {
			return code
		}
	}
	fmt.Fprintf(stdout, "jst check: %s is usable by jackstay %s.\n", path, version.Version)
	if adoptSection := loaded.Section("adopt"); adoptSection != nil {
		pin, _ := adoptSection["pin"].(string)
		if note := version.PinNote(version.Version, pin); note != "" {
			fmt.Fprintf(stdout, "jst check: note: %s\n", note)
		}
	}
	if note := config.OutputNote(loaded.Section("guard")); note != "" {
		fmt.Fprintf(stdout, "jst check: note: %s\n", note)
	}
	if section := loaded.Section("test"); section != nil {
		warnings := Warnings(section, config.ProjectName(root, loaded, start))
		warnings = append(warnings, scopes.DefaultBranchWarnings(section, loaded.Section("receipts"), defaultBranches(root))...)
		for _, warning := range warnings {
			fmt.Fprintf(stdout, "jst check: warning: %s\n", warning)
		}
	}
	return 0
}

// printEffective is `jst check --effective`: the usable file at path with its `extends` applied, as
// JSON; with origins, each value's path and where it came from instead, one per line.
func printEffective(path string, origins bool, stdout, stderr io.Writer) int {
	merged, from, err := config.ReadResolved(path)
	if err != nil {
		fmt.Fprintf(stderr, "jst check: %s: %v\n", path, err)
		return 2
	}
	if origins {
		keys := make([]string, 0, len(from))
		width := 0
		for key := range from {
			keys = append(keys, key)
			width = max(width, len(key))
		}
		sort.Strings(keys)
		for _, key := range keys {
			fmt.Fprintf(stdout, "%-*s  %s\n", width, key, from[key])
		}
		return 0
	}
	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "jst check: %v\n", err)
		return 2
	}
	fmt.Fprintf(stdout, "%s\n", data)
	return 0
}

// preset is `jst check --preset NAME`: the text of a preset jackstay ships; `list` names them.
func preset(name string, stdout, stderr io.Writer) int {
	if name == "list" {
		for _, known := range config.PresetNames() {
			fmt.Fprintln(stdout, config.PresetPrefix+known)
		}
		return 0
	}
	data, err := config.Preset(name)
	if err != nil {
		fmt.Fprintf(stderr, "jst check: %v\n", err)
		return 2
	}
	_, _ = stdout.Write(data)
	return 0
}

// Warnings are what `jst check` says about a usable `test` section: a scope or step that runs with
// no timeout (none of its own, none for the section), and a scope that runs a step measured above
// a minute before one measured below ten seconds (medians of the project's run record).
func Warnings(section map[string]any, project string) []string {
	var found []string
	_, sectionTimeout := section["timeout"]
	for _, kind := range []string{"scopes", "steps"} {
		entries, _ := section[kind].(map[string]any)
		for _, name := range sortedNames(entries) {
			entry, _ := entries[name].(map[string]any)
			_, runs := entry["run"]
			_, timeout := entry["timeout"]
			if runs && !timeout && !sectionTimeout {
				found = append(found, fmt.Sprintf("`test.%s.%s` has no timeout (none for it, none for the section): it runs unbounded", kind, name))
			}
		}
	}
	if project == "" {
		return found
	}
	medians := stepMedians(project)
	declared, _ := section["scopes"].(map[string]any)
	for _, name := range sortedNames(declared) {
		entry, _ := declared[name].(map[string]any)
		_, listed := entry["steps"]
		if _, depends := entry["deps"]; !listed && !depends {
			continue
		}
		order := scopes.RunOrder(section, name, runtime.GOOS)
		for index, dear := range order {
			if medians[dear] <= dearSeconds {
				continue
			}
			cheap := ""
			for _, later := range order[index+1:] {
				if seconds, measured := medians[later]; measured && seconds < cheapSeconds {
					cheap = later
					break
				}
			}
			if cheap != "" {
				found = append(found, fmt.Sprintf("`test.scopes.%s`: the step %s (median %.0f s) comes before %s (median %.1f s): "+
					"cheap first, so that a failure is found early", name, dear, medians[dear], cheap, medians[cheap]))
				break
			}
		}
	}
	return found
}

// defaultBranches are the names the default branch may go by in a test step's words: the one
// origin/HEAD points at as fetched, then `main` and `master`.
func defaultBranches(root string) []string {
	var names []string
	if found, err := remote.FetchedDefault(context.Background(), gitcli.Git{Dir: root}, "origin"); err == nil {
		names = append(names, found.Short)
	}
	for _, name := range []string{"main", "master"} {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// sortedNames are an object's member names, sorted (a Go map has no order of its own).
func sortedNames(members map[string]any) []string {
	names := make([]string, 0, len(members))
	for name := range members {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// stepMedians are the median seconds of each step or scope from the run record's finished runs
// of a project.
func stepMedians(project string) map[string]float64 {
	var files []string
	for _, name := range []string{"runs.1.jsonl", "runs.jsonl"} {
		if shared, err := homedir.SharedPath(name); err == nil {
			files = append(files, shared)
		}
	}
	seen := map[string][]float64{}
	for _, file := range files {
		for _, record := range readLines(file) {
			outcome, _ := record["outcome"].(string)
			if record["event"] != "run" || record["project"] != project ||
				(outcome != "passed" && outcome != "exited-0" && outcome != "failed") {
				continue
			}
			name, _ := record["step"].(string)
			if name == "" {
				name, _ = record["scope"].(string)
			}
			seconds, isNumber := record["seconds"].(float64)
			if name != "" && isNumber {
				seen[name] = append(seen[name], seconds)
			}
		}
	}
	medians := map[string]float64{}
	for name, values := range seen {
		slices.Sort(values)
		middle := len(values) / 2
		if len(values)%2 == 1 {
			medians[name] = values[middle]
		} else {
			medians[name] = (values[middle-1] + values[middle]) / 2
		}
	}
	return medians
}

// readLines are a log's records; a line that is not a JSON object is skipped.
func readLines(file string) []map[string]any {
	handle, err := os.Open(file) // #nosec G304 -- jackstay's own log
	if err != nil {
		return nil
	}
	defer func() { _ = handle.Close() }()
	var found []map[string]any
	scanner := bufio.NewScanner(handle)
	scanner.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for scanner.Scan() {
		var record map[string]any
		if json.Unmarshal([]byte(strings.ToValidUTF8(scanner.Text(), "�")), &record) == nil && record != nil {
			found = append(found, record)
		}
	}
	return found
}

// releaseRules runs changes.Check for the project around start: 0 when nothing is wrong, 2 with
// each problem named (or the validator's own fatal error with its status).
func releaseRules(start string, stderr io.Writer) int {
	project, err := changes.LoadProjectAt(start)
	if err == nil {
		var problems []string
		problems, _, err = changes.Check(project)
		if err == nil {
			for _, problem := range problems {
				fmt.Fprintf(stderr, "jst check: %s\n", problem)
			}
			if len(problems) > 0 {
				return 2
			}
			return 0
		}
	}
	fmt.Fprintf(stderr, "jst check: %v\n", err)
	var failure *changes.Problem
	if errors.As(err, &failure) && failure.Code != 0 {
		return failure.Code
	}
	return 2
}

// ConfigProblems are what `jst check` finds wrong in a jackstay.json's content, every section judged: the
// table of keys, each section's meaning, `review`'s, `test`'s, `changes`'s and `release`'s rules. The release
// rules, which read the tree, are not among them. `jst adopt` judges the file it would write with
// it (docs/design/adopt.md section 4).
func ConfigProblems(parsed config.Config) []string {
	var found []string
	sectionProblems := config.SectionProblems(parsed)
	for _, section := range sectionProblems.Sections() {
		found = append(found, sectionProblems.Of(section)...)
	}
	if len(found) > 0 {
		return found
	}
	if parsed.Section("review") != nil {
		_, problems := review.SettingsOf(parsed)
		found = append(found, problems...)
	}
	if section := parsed.Section("test"); section != nil {
		found = append(found, scopes.Problems(section)...)
	}
	if parsed.Section("release") != nil {
		_, problems := release.SettingsOf(parsed)
		found = append(found, problems...)
	} else if parsed.Section("changes") != nil {
		if _, err := changes.SettingsOf(parsed); err != nil {
			found = append(found, err.Error())
		}
	}
	return found
}
