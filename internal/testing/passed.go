package scopes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/receipts"
)

func init() {
	cli.Register(cli.Command{Name: "test passed", Summary: "whether a scope passed on a commit, from the run log; nothing is run",
		Usage: queryHelp, Run: PassedCommand})
}

// endFields are what a run's last line says beyond its outcome, so that a reader can tell what
// the pass stands for: whether the tree was still clean when the run ended, the tree id of its
// head, and the digest of the graph it walked from the scopes asked for.
func (proj *project) endFields(fields map[string]any, asked []string) {
	fields["clean_at_end"] = proj.cleanAtEnd()
	fields["tree"] = nullableText(proj.treeOf(proj.runLog.Where.Head))
	fields["graph"] = graphDigest(proj.section, asked)
}

// cleanAtEnd says the checkout is still at the head the run began on, with nothing changed,
// staged or untracked; on a clean copy, also that its guard found nothing.
func (proj *project) cleanAtEnd() bool {
	if proj.treeProblem("") != "" {
		return false
	}
	status, err := proj.git(proj.ctx, proj.root, "status", "--porcelain")
	return err == nil && strings.TrimSpace(string(status)) == "" && proj.runLog.Where.Head != "" &&
		proj.head() == proj.runLog.Where.Head
}

// treeOf is the tree id of a commit in the checkout, or "".
func (proj *project) treeOf(commit string) string {
	if commit == "" {
		return ""
	}
	return strings.TrimSpace(string(proj.gitText("rev-parse", "--verify", "--quiet", commit+"^{tree}")))
}

// graphDigest is the SHA-256 of the graph a run walks from the scopes asked for, as the test
// section defines it: every node reachable through deps on any system, by name, with what the
// test cache's node hash takes from the definition (the words as written, folder, judge, kind,
// timeout, environment, requires, toolchain) and its deps, systems and ci; and the section's
// leftovers. The test names and base a run is given, and the inputs, are not part of it.
func graphDigest(section map[string]any, asked []string) string {
	nodes := map[string]any{}
	var visit func(name string)
	visit = func(name string) {
		if _, seen := nodes[name]; seen {
			return
		}
		kind, entry := find(section, name)
		if entry == nil {
			nodes[name] = nil
			return
		}
		var node map[string]any
		if isComposite(entry) {
			node = map[string]any{"kind": kind}
		} else {
			chosen := resolve(section, name, kind, entry)
			node = definition(chosen, chosen.run, filepath.Clean(chosen.cwd))
			node["step_kind"], node["toolchain"] = chosen.stepKind, entry["toolchain"]
		}
		node["deps"], node["requires"], node["systems"], node["ci"] = nonNil(depsOf(entry)), entry["requires"], entry["systems"], entry["ci"]
		nodes[name] = node
		for _, dep := range depsOf(entry) {
			visit(dep)
		}
	}
	for _, name := range asked {
		visit(name)
	}
	data, _ := json.Marshal(map[string]any{"asked": nonNil(asked), "nodes": nodes, "leftovers": items(section["leftovers"])})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

const queryUsage = "usage: jst test passed --scope SCOPE [--commit REV] [--project NAME] [--json]"

const queryHelp = queryUsage + `

Says whether the run log holds a pass of SCOPE on REV (default HEAD), running nothing: a whole run
of that scope (not one nested in another run), ended ` + "`passed`" + `, from a tree that was clean at its
start and at its end, at that commit and its tree, over the same graph as jackstay.json here
defines now (its nodes' words, deps, judges and checks). A pass over another graph, a run that
ended exited-0 or left-to-ci, and a pass a step's change to the tree made unjudged do not count.
The run log is a plain file of this account: evidence for its own tools, not an attestation.
  --scope SCOPE    a scope of jackstay.json (` + "`gate`" + `, ` + "`full`" + `, ` + "`x-…`" + `)
  --commit REV     the commit asked about (default HEAD)
  --project NAME   the project's name (default jackstay.json's)
  --json           the answer and the run's line as JSON

exit: 0 a pass is in the record; 1 none is; 2 the request, the commit or jackstay.json cannot be used.

example: jst test passed --scope gate --commit HEAD
`

// PassedCommand is `jst test passed --scope SCOPE [--commit REV] [--project NAME] [--json]`.
func PassedCommand(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	base, err := newTester(stdout, stderr)
	if err != nil {
		unreadableFolder(stderr, err)
		return statusRefused
	}
	return base.passed(args)
}

func (base *tester) passed(args []string) int {
	var scope, project string
	revision := "HEAD"
	asJSON := false
	for len(args) > 0 {
		switch {
		case args[0] == "--scope" && len(args) > 1:
			scope, args = args[1], args[2:]
		case args[0] == "--commit" && len(args) > 1:
			revision, args = args[1], args[2:]
		case args[0] == "--project" && len(args) > 1:
			project, args = args[1], args[2:]
		case args[0] == "--json":
			asJSON, args = true, args[1:]
		default:
			fmt.Fprintln(base.stderr, queryUsage)
			return statusRefused
		}
	}
	if scope == "" || strings.HasPrefix(revision, "-") {
		fmt.Fprintln(base.stderr, queryUsage)
		return statusRefused
	}
	proj, err := base.open(options{project: project})
	if err == nil && !has(objectOf(proj.section["scopes"]), scope) {
		err = refused("`" + scope + "` is not a scope of " + proj.name + "; its scopes: " +
			joinComma(sortedKeys(objectOf(proj.section["scopes"]))))
	}
	commit, tree := "", ""
	if err == nil {
		commit = strings.TrimSpace(string(proj.gitText("rev-parse", "--verify", "--quiet", revision+"^{commit}")))
		tree = proj.treeOf(commit)
		if commit == "" || tree == "" {
			err = refused("`" + revision + "` is not a commit")
		}
	}
	if err != nil {
		base.say("%v", err)
		return statusRefused
	}
	want := passWanted{project: proj.name, scope: scope, commit: commit, tree: tree,
		graph: graphDigest(proj.section, []string{scope})}
	found, near := want.find(receipts.ReadRecords(base.logPaths()))
	if asJSON {
		answer := map[string]any{"passed": found != nil, "project": want.project, "scope": scope, "commit": commit,
			"tree": tree, "graph": want.graph, "run": found}
		data, _ := json.MarshalIndent(answer, "", "  ")
		fmt.Fprintln(base.stdout, string(data))
	}
	if found == nil {
		why := ""
		if near != "" {
			why = "; the newest run of it on that commit " + near
		}
		base.say("no pass of %s on %s is in the record%s", scope, short(commit), why)
		return 1
	}
	if !asJSON {
		run := found.Text("gate_run_id")
		if run == "" {
			run = found.Text("run_id")
		}
		fmt.Fprintf(base.stdout, "%s passed on %s (run %s, ended %s)\n", scope, short(commit), run, found.Text("at"))
	}
	return 0
}

// passWanted is the pass `jst test passed` looks for.
type passWanted struct{ project, scope, commit, tree, graph string }

// find is the newest record that is the wanted pass (nil when none) and, failing that, why the
// newest run of the scope on the commit does not count ("" when there is none).
func (want passWanted) find(records []receipts.Record) (receipts.Record, string) {
	var found receipts.Record
	near := ""
	for _, record := range records {
		switch record.Text("event") {
		case receipts.EventGate:
		case receipts.EventRun:
			if _, step := record["gate_run_id"]; step {
				continue
			}
		default:
			continue
		}
		if record.Text("project") != want.project || record.Inside() || record.Text("scope") != want.scope ||
			record.Text("head") != want.commit {
			continue
		}
		// A run asked for as another scope (`jst test changed` selecting this one) is not this scope's whole run.
		if asked := record.Text("asked"); asked != "" && asked != want.scope {
			continue
		}
		if why := want.missing(record); why != "" {
			near = why
			continue
		}
		found, near = record, ""
	}
	return found, near
}

// missing is why a run of the scope on the commit is not the wanted pass, or "".
func (want passWanted) missing(record receipts.Record) string {
	switch {
	case record.Text("outcome") != receipts.OutcomePassed:
		return "ended " + record.Text("outcome")
	case record["clean"] != true:
		return "began on a tree that was not clean"
	case record["clean_at_end"] != true:
		return "ended on a tree that was not clean"
	case record.Text("tree") != want.tree:
		return "has no tree id or another one"
	case record.Text("graph") != want.graph:
		return "ran another graph than jackstay.json defines now"
	}
	return ""
}
