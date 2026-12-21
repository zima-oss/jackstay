package receipts

import "slices"

// PassFor says whether scope passed at tip for project by the run log's records, and what lacks a
// pass when it did not: nil when it passed; else the nodes with none, down to the first without a
// pass on every path (the scope itself when it has no deps). deps gives a composite node's deps
// (none for a node that runs a command).
//
// A node passes at tip when a record of the project, with `head` tip and a tree clean at its start
// (`clean` true; `clean_at_end` not false), whole (not `narrowed`, not `partial`), is
//   - a `run` or `cached` record of the node (its `scope`, or its `step` in a gate) with outcome
//     `passed`;
//   - a `gate` record of the node (its `scope`) with outcome `passed`, or one whose step list names
//     the node with outcome `passed`.
//
// A composite passes when it has such a record itself, or when every dep passes at tip by these
// rules; a dep never passes because its composite did not run.
func PassFor(records []Record, project, tip, scope string, deps func(string) []string) []string {
	passed := map[string]bool{}
	for _, record := range records {
		for _, node := range passedNodes(record, project, tip) {
			passed[node] = true
		}
	}
	visiting := map[string]bool{}
	var missing func(node string) []string
	missing = func(node string) []string {
		if passed[node] {
			return nil
		}
		under := deps(node)
		if len(under) == 0 || visiting[node] {
			return []string{node}
		}
		visiting[node] = true
		defer delete(visiting, node)
		var found []string
		for _, dep := range under {
			for _, name := range missing(dep) {
				if !slices.Contains(found, name) {
					found = append(found, name)
				}
			}
		}
		return found
	}
	return missing(scope)
}

// passedNodes are the nodes a record vouches for as passed at tip (none for a record that does not
// count).
func passedNodes(record Record, project, tip string) []string {
	_, partial := record["partial"]
	if record.Text("project") != project || record.Text("head") != tip || record["clean"] != true ||
		record["clean_at_end"] == false || record["narrowed"] == true || partial {
		return nil
	}
	switch record.Text("event") {
	case EventRun, EventCached:
		if record.Text("outcome") != OutcomePassed {
			return nil
		}
		if scope := record.Text("scope"); scope != "" {
			return []string{scope}
		}
		if step := record.Text("step"); step != "" {
			return []string{step}
		}
	case EventGate:
		var found []string
		if record.Text("outcome") == OutcomePassed && record.Text("scope") != "" {
			found = append(found, record.Text("scope"))
		}
		steps, _ := record["steps"].([]any)
		for _, raw := range steps {
			line, _ := raw.(map[string]any)
			name, _ := line["step"].(string)
			if outcome, _ := line["outcome"].(string); name != "" && outcome == OutcomePassed {
				found = append(found, name)
			}
		}
		return found
	}
	return nil
}
