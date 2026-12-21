package guard

import (
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/zima-oss/jackstay/internal/config"
)

// Output shortening (experimental; `guard.output`, docs/guide/guard.md): a single command likely to
// print more than the project's limit is hinted at (mode hint, the row large-output, which only
// warns) or run through `jst out` (mode rewrite, the hook's updatedInput). Without `guard.output`
// nothing here runs.

func init() {
	table = append(table, Rule{ID: config.LargeOutputRule, Program: "cat, sed, grep, rg, git",
		Why:     "it may print more than the project's output limit, and what it prints fills the agent's context",
		Instead: "a narrower form of the command"})
}

// outputHint is the large-output finding for the line in mode hint.
func outputHint(line string, settings Settings) []Finding {
	mode, limit := config.OutputShortening(settings.Guard)
	if mode != config.OutputHint {
		return nil
	}
	shown, instead, large := largeOutput(line, settings, limit)
	if !large {
		return nil
	}
	return []Finding{{Rule: config.LargeOutputRule, Command: shown,
		Why:     fmt.Sprintf("it may print more than the project's output limit (%d KiB), and what it prints fills the agent's context", limit/1024),
		Instead: instead}}
}

// outputRewrite is the line run through `jst out` in mode rewrite, or "" when it stays as it is.
func outputRewrite(line string, settings Settings) string {
	mode, limit := config.OutputShortening(settings.Guard)
	if mode != config.OutputRewrite || Level(config.LargeOutputRule, settings.Guard) == config.LevelOff {
		return ""
	}
	if _, _, large := largeOutput(line, settings, limit); !large {
		return ""
	}
	_, start, _ := plainCommand(line)
	// The prefix goes where the command starts: a comment before it stays where it is.
	return strings.TrimSpace(line[:start] + "jst out -- " + line[start:])
}

// largeOutput judges a line: whether it is one plain command likely to print more than limit bytes,
// the command as shown and the narrower form. A compound line, a pipeline, a redirection, a
// subshell, an assignment or a word only known when it runs is never judged.
func largeOutput(line string, settings Settings, limit int) (string, string, bool) {
	words, _, ok := plainCommand(line)
	if !ok {
		return "", "", false
	}
	shown := strings.Join(words, " ")
	folder := settings.Folder
	if folder == "" || !path.IsAbs(folder) {
		return "", "", false
	}
	switch path.Base(words[0]) {
	case "cat":
		if file, size := largestFile(fileOperands(words[1:], nil, false), folder); size > int64(limit) {
			return shown, fmt.Sprintf("%s is %d KiB: `sed -n 1,200p %s` reads a part of it, `grep -n PATTERN %s` finds the lines you need",
				file, size/1024, file, file), true
		}
	case "sed":
		if quietSed(words[1:]) {
			return "", "", false
		}
		if file, size := largestFile(fileOperands(words[1:], sedValued, !scriptGiven(words[1:], "-e", "-f", "--expression", "--file")), folder); size > int64(limit) {
			return shown, fmt.Sprintf("%s is %d KiB: `sed -n 1,200p %s` prints a part of it", file, size/1024, file), true
		}
	case "grep", "egrep", "fgrep", "rg":
		if wideSearch(path.Base(words[0]), words[1:], folder, settings.ProjectRoot) {
			return shown, "`grep -rl PATTERN PATH` names the files, `-c` counts the matches, `-m N` stops after N; " +
				"or search a narrower PATH", true
		}
	case "git":
		if wideHistory(words[1:], folder) {
			return shown, "`git log -n 20` (or another count), `--stat` or `--name-only`, or a path after `--`", true
		}
	}
	return "", "", false
}

// plainCommand is the words of a line that is one simple command of literal words, and the offset
// in the line where the command starts, or false.
func plainCommand(line string) ([]string, int, bool) {
	file, err := syntax.NewParser().Parse(strings.NewReader(line), "")
	if err != nil || len(file.Stmts) != 1 {
		return nil, 0, false
	}
	stmt := file.Stmts[0]
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || stmt.Background || stmt.Coprocess || stmt.Negated || len(stmt.Redirs) > 0 || len(call.Assigns) > 0 || len(call.Args) == 0 {
		return nil, 0, false
	}
	words := make([]string, 0, len(call.Args))
	for _, word := range call.Args {
		text, known := literalText(word)
		if !known {
			return nil, 0, false
		}
		words = append(words, text)
	}
	if name := path.Base(words[0]); name == "jst" || name == "jackstay" {
		return nil, 0, false // jst's own words, which the guard does not read into
	}
	return words, int(call.Args[0].Pos().Offset()), true
}

// literalText is a word's text when every part of it is literal: unquoted without an escape or a
// pattern character, single-quoted, or double-quoted without an expansion.
func literalText(word *syntax.Word) (string, bool) {
	var built strings.Builder
	for _, part := range word.Parts {
		switch typed := part.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(typed.Value, `\*?[{~`) {
				return "", false
			}
			built.WriteString(typed.Value)
		case *syntax.SglQuoted:
			if typed.Dollar {
				return "", false
			}
			built.WriteString(typed.Value)
		case *syntax.DblQuoted:
			for _, inner := range typed.Parts {
				literal, ok := inner.(*syntax.Lit)
				if !ok || strings.Contains(literal.Value, `\`) {
					return "", false
				}
				built.WriteString(literal.Value)
			}
		default:
			return "", false
		}
	}
	return built.String(), true
}

// sedValued are sed's options that take the next word.
var sedValued = []string{"-e", "-f", "-l", "--expression", "--file", "--line-length"}

// quietSed says sed prints only what its script asks for (`-n`), or writes the files in place.
func quietSed(words []string) bool {
	for _, word := range words {
		switch {
		case word == "--":
			return false
		case word == "--quiet" || word == "--silent" || strings.HasPrefix(word, "--in-place"):
			return true
		case strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") && len(word) > 1:
			letters := word[1:]
			if cut := strings.IndexAny(letters, "efl"); cut >= 0 {
				letters = letters[:cut]
			}
			if strings.ContainsAny(letters, "ni") {
				return true
			}
		}
	}
	return false
}

// scriptGiven says an option in words gives the script, so the first operand is a file.
func scriptGiven(words []string, options ...string) bool {
	for _, word := range words {
		if word == "--" {
			return false
		}
		for _, option := range options {
			if word == option || (strings.HasPrefix(option, "--") && strings.HasPrefix(word, option+"=")) ||
				(!strings.HasPrefix(option, "--") && strings.HasPrefix(word, option) && !strings.HasPrefix(word, "--")) {
				return true
			}
		}
	}
	return false
}

// fileOperands are the operands of words, the values of valued options skipped; skipFirst drops the
// first (a script or a pattern).
func fileOperands(words, valued []string, skipFirst bool) []string {
	var found []string
	over := false
	for index := 0; index < len(words); index++ {
		word := words[index]
		switch {
		case over || word == "-" || !strings.HasPrefix(word, "-"):
			found = append(found, word)
		case word == "--":
			over = true
		case slices.Contains(valued, word):
			index++
		}
	}
	if skipFirst && len(found) > 0 {
		found = found[1:]
	}
	return found
}

// largestFile is the largest regular file of the names, from folder, and its size.
func largestFile(names []string, folder string) (string, int64) {
	largest, size := "", int64(-1)
	for _, name := range names {
		place := name
		if !path.IsAbs(place) {
			place = path.Join(folder, place)
		}
		status, err := os.Stat(place)
		if err != nil || !status.Mode().IsRegular() {
			continue
		}
		if status.Size() > size {
			largest, size = name, status.Size()
		}
	}
	return largest, size
}

// The options of grep and rg that bound what they print, and those that take the next word.
var (
	searchBounds = map[string]bool{"-l": true, "-L": true, "-c": true, "-m": true, "-q": true,
		"--files-with-matches": true, "--files-without-match": true, "--count": true, "--count-matches": true,
		"--max-count": true, "--quiet": true, "--files": true}
	searchValued = map[string]string{
		"grep": "efmABCdD",
		"rg":   "efmABCgtTMjE",
	}
	searchLongValued = []string{"--regexp", "--file", "--max-count", "--after-context", "--before-context", "--context",
		"--include", "--exclude", "--exclude-dir", "--glob", "--type", "--type-not", "--max-columns", "--threads", "--encoding",
		"--devices", "--directories", "--binary-files", "--label"}
)

// wideSearch says a grep or rg searches the whole project, or more, recursively, with nothing bounding
// what it prints.
func wideSearch(program string, words []string, folder, top string) bool {
	if program != "rg" {
		program = "grep"
	}
	valued := searchValued[program]
	recursive, patternGiven := program == "rg", false
	var operands []string
	over := false
	for index := 0; index < len(words); index++ {
		word := words[index]
		switch {
		case over || word == "-" || !strings.HasPrefix(word, "-"):
			operands = append(operands, word)
		case word == "--":
			over = true
		case strings.HasPrefix(word, "--"):
			name, _, withValue := strings.Cut(word, "=")
			if searchBounds[name] {
				return false
			}
			switch name {
			case "--recursive", "--dereference-recursive":
				recursive = true
			case "--regexp", "--file":
				patternGiven = true
			}
			if !withValue && slices.Contains(searchLongValued, name) {
				index++
			}
		default:
			letters := word[1:]
			for position, letter := range letters {
				if searchBounds["-"+string(letter)] {
					return false
				}
				switch letter {
				case 'r', 'R':
					recursive = recursive || program == "grep"
				case 'e', 'f':
					patternGiven = true
				}
				if strings.ContainsRune(valued, letter) {
					if position == len(letters)-1 {
						index++ // the value is the next word
					}
					break // the rest of the cluster is the value
				}
			}
		}
	}
	if !recursive {
		return false
	}
	if !patternGiven && len(operands) > 0 {
		operands = operands[1:]
	}
	if top == "" {
		top = folder
	}
	if len(operands) == 0 {
		operands = []string{"."}
	}
	whole := realPath(top)
	for _, operand := range operands {
		place := operand
		if !path.IsAbs(place) {
			place = path.Join(folder, place)
		}
		if !atOrUnder(whole, realPath(place)) {
			return false // a path narrower than the top
		}
	}
	return true
}

// gitGlobalValued are git's options before the subcommand that take the next word.
var gitGlobalValued = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace"}

// historyBounds are the options of git log, show and diff that bound what they print.
var (
	historyBounds = []string{"--stat", "--shortstat", "--numstat", "--dirstat", "--name-only", "--name-status", "--summary",
		"--no-patch", "--quiet", "--max-count", "--compact-summary", "-s"}
	countOption = regexp.MustCompile(`^-(?:n[0-9]*|[0-9]+)$`)
)

// wideHistory says a git log, show or diff runs without a count, a summary form or a path.
func wideHistory(words []string, folder string) bool {
	index := 0
	for index < len(words) && strings.HasPrefix(words[index], "-") {
		if slices.Contains(gitGlobalValued, words[index]) {
			index++
		}
		index++
	}
	if index >= len(words) || !slices.Contains([]string{"log", "show", "diff"}, words[index]) {
		return false
	}
	rest := words[index+1:]
	for position, word := range rest {
		name, _, _ := strings.Cut(word, "=")
		switch {
		case word == "--":
			return position == len(rest)-1 // a path after `--` narrows it
		case countOption.MatchString(word) || slices.Contains(historyBounds, name) || strings.HasPrefix(name, "--stat") ||
			strings.HasPrefix(name, "--dirstat"):
			return false
		case !strings.HasPrefix(word, "-"):
			if strings.Contains(word, ":") || fileExists(path.Join(folder, word)) || (path.IsAbs(word) && fileExists(word)) {
				return false // a path, or a file at a revision
			}
		}
	}
	return true
}

// rewroteText tells the agent the hook ran the command through `jst out`.
func rewroteText(rewritten string) string {
	return "jst guard ran this command as `" + rewritten + "` (output shortening, experimental): past the project's " +
		"output limit its middle is cut, and the line that says so names `jst out show ID --lines A-B`, which prints it"
}
