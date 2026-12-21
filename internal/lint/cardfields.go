package lint

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/series"
	"github.com/zima-oss/jackstay/internal/strictjson"
)

// Rule ids of a card's fields (docs/design/implementation.md section 4.1). Each fires only where
// its field, or the state that needs it, is written.
const (
	RuleDependsUnknown  = "card-depends-unknown"
	RuleDependsCycle    = "card-depends-cycle"
	RuleBlockedShape    = "card-blocked-shape"
	RuleDecidesSeries   = "card-decides-unknown-series"
	RuleDroppedNoRecord = "card-dropped-without-decision"
	RuleStageShape      = "card-stage-shape"
	RuleTouchesShape    = "card-touches-shape"
)

// blockedOnKindsListed are the kinds of `blocked_on`, for a message.
const blockedOnKindsListed = "`owner`, `card` or `external`"

// recordID is a record's ID: a series name, a dash, its number.
var recordID = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]*)-([0-9]+)$`)

// cardFile is one card's front matter as the field rules read it.
type cardFile struct {
	path   string
	matter map[string]any
}

// cardFields judges the fields `depends_on`, `blocked_on`, `decides`, `dropped_by`, `stage` and `touches` of
// every card file, and, on a new card (`first_new` on), that state `blocked` carries `blocked_on` and state
// `dropped` carries `dropped_by`. A card whose front matter is not one JSON object is left to the
// other rules.
func cardFields(loaded config.Config, section map[string]any, rules cards.Rules, files Files, paths []string) ([]Finding, error) {
	byID := rules.Files(paths)
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	read := map[string]cardFile{}
	for _, id := range ids {
		filePath := byID[id][0]
		data, _, err := files.Read(filePath)
		if err != nil {
			return nil, err
		}
		matter, ok := frontMatter(data)
		if !ok {
			continue
		}
		var object map[string]any
		if strictjson.Unmarshal(matter, &object) != nil {
			continue
		}
		read[id] = cardFile{path: filePath, matter: object}
	}
	records := recordNumbers(loaded, paths)
	firstNew, _ := section["first_new"].(string)
	var found []Finding
	graph := map[string][]string{}
	for _, id := range ids {
		card, ok := read[id]
		if !ok {
			continue
		}
		isNew := newCard(firstNew, id)
		dependsOn, problems := cardDependencies(card, byID)
		graph[id] = dependsOn
		found = append(found, problems...)
		found = append(found, blockedOn(card, byID, isNew)...)
		if value, has := card.matter["decides"]; has {
			text, isText := value.(string)
			if parts := recordID.FindStringSubmatch(text); !isText || parts == nil || records[parts[1]] == nil {
				found = append(found, Finding{Rule: RuleDecidesSeries, Text: fmt.Sprintf("%s: `decides` (%v) is not the ID of a record of a series in `ids`", card.path, value)})
			}
		}
		found = append(found, droppedBy(card, records, isNew)...)
		if value, has := card.matter["stage"]; has {
			if text, isText := value.(string); !isText || strings.TrimSpace(text) == "" {
				found = append(found, Finding{Rule: RuleStageShape, Text: fmt.Sprintf("%s: `stage` (%v) is not a name: `jst cards --stage` would not find the card", card.path, value)})
			}
		}
		if value, has := card.matter["touches"]; has {
			if problem := TouchesProblem(loaded, value); problem != "" {
				found = append(found, Finding{Rule: RuleTouchesShape, Text: fmt.Sprintf("%s: `touches` %s", card.path, problem)})
			}
		}
	}
	return append(found, dependencyCycles(graph)...), nil
}

// TouchesProblem is what is wrong with a card's `touches`, or "": it is a list of path-set names
// (`paths.sets`) and globs in the shared matcher's syntax, as `jst cards brief` reads it.
func TouchesProblem(loaded config.Config, value any) string {
	list, isList := value.([]any)
	if !isList {
		return fmt.Sprintf("(%v) is not a list of path-set names and globs", value)
	}
	sets := loaded.PathSets()
	for _, item := range list {
		text, isText := item.(string)
		if !isText || strings.TrimSpace(text) == "" {
			return fmt.Sprintf("holds %v, which is not a path-set name or a glob", item)
		}
		if _, isSet := sets[text]; isSet {
			continue
		}
		if problem := config.PathGlobProblem(text); problem != "" {
			return fmt.Sprintf("holds %q, which is no set of `paths.sets` and no glob: %s", text, problem)
		}
	}
	return ""
}

// newCard says whether a card is numbered `first_new` or above, with the same prefix.
func newCard(firstNew, id string) bool {
	if firstNew == "" {
		return false
	}
	prefix, number, ok := series.NumberOf(id)
	firstPrefix, first, firstOK := series.NumberOf(firstNew)
	return ok && firstOK && prefix == firstPrefix && number >= first
}

// recordNumbers are the numbers each series of `ids` has a record file for, by series name: a file
// named as `ids.<S>.files` says, not a backup or another name that only takes the number.
func recordNumbers(loaded config.Config, paths []string) map[string]map[int]bool {
	found := map[string]map[int]bool{}
	for name, value := range loaded.Section("ids") {
		entry, _ := value.(map[string]any)
		pattern, _ := entry["files"].(string)
		found[name] = map[int]bool{}
		matcher, err := series.Exact(pattern)
		if err != nil {
			continue // jackstay.json's own check names a bad pattern
		}
		for _, filePath := range paths {
			if match := matcher.FindStringSubmatch(filePath); match != nil {
				if number, err := strconv.Atoi(match[1]); err == nil {
					found[name][number] = true
				}
			}
		}
	}
	return found
}

func cardDependencies(card cardFile, byID map[string][]string) ([]string, []Finding) {
	value, has := card.matter["depends_on"]
	if !has {
		return nil, nil
	}
	listed, isList := value.([]any)
	if !isList {
		return nil, []Finding{{Rule: RuleDependsUnknown, Text: card.path + ": `depends_on` is not a list of card IDs"}}
	}
	var dependsOn []string
	var found []Finding
	for _, item := range listed {
		id, isText := item.(string)
		if !isText || len(byID[id]) == 0 {
			found = append(found, Finding{Rule: RuleDependsUnknown, Text: fmt.Sprintf("%s: `depends_on` names %v, which has no card file", card.path, item)})
			continue
		}
		dependsOn = append(dependsOn, id)
	}
	return dependsOn, found
}

func blockedOn(card cardFile, byID map[string][]string, isNew bool) []Finding {
	value, has := card.matter["blocked_on"]
	if !has {
		if isNew && card.matter["state"] == "blocked" {
			return []Finding{{Rule: RuleBlockedShape, Text: card.path + ": state `blocked` and no `blocked_on` saying on what (" + blockedOnKindsListed + ", with `since`)"}}
		}
		return nil
	}
	shape := func(text string) []Finding {
		return []Finding{{Rule: RuleBlockedShape, Text: card.path + ": `blocked_on` " + text}}
	}
	members, isObject := value.(map[string]any)
	if !isObject {
		return shape("is not an object")
	}
	var kinds []string
	for _, kind := range []string{"owner", "card", "external"} {
		if _, has := members[kind]; has {
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) != 1 {
		return shape("names " + strconv.Itoa(len(kinds)) + " kinds; it names one: " + blockedOnKindsListed)
	}
	for name := range members {
		if !slices.Contains([]string{"owner", "card", "external", "since", "was", "options"}, name) {
			return shape(fmt.Sprintf("has a member %q it does not know", name))
		}
	}
	if _, has := members["options"]; has && kinds[0] != "owner" {
		return shape("has `options` and is not a question to the owner")
	}
	since, _ := members["since"].(string)
	if _, err := time.Parse(time.DateOnly, since); err != nil {
		return shape("needs `since`, the date it was blocked (YYYY-MM-DD)")
	}
	if was, has := members["was"]; has {
		if text, isText := was.(string); !isText || text == "" {
			return shape("`was` is not a state")
		}
	}
	switch kinds[0] {
	case "owner":
		if text, isText := members["owner"].(string); !isText || strings.TrimSpace(text) == "" {
			return shape("`owner` is not a question")
		}
		if options, has := members["options"]; has {
			listed, isList := options.([]any)
			if !isList || len(listed) == 0 || slices.ContainsFunc(listed, func(item any) bool { text, isText := item.(string); return !isText || text == "" }) {
				return shape("`options` is not a list of answers")
			}
		}
	case "card":
		id, isText := members["card"].(string)
		if !isText || len(byID[id]) == 0 {
			return shape(fmt.Sprintf("names card %v, which has no card file", members["card"]))
		}
	case "external":
		text, _ := members["external"].(string)
		link, err := url.Parse(text)
		if err != nil || (link.Scheme != "https" && link.Scheme != "http") || link.Host == "" {
			return shape(fmt.Sprintf("`external` (%v) is not an http or https link", members["external"]))
		}
	}
	return nil
}

func droppedBy(card cardFile, records map[string]map[int]bool, isNew bool) []Finding {
	value, has := card.matter["dropped_by"]
	if !has {
		if isNew && card.matter["state"] == "dropped" {
			return []Finding{{Rule: RuleDroppedNoRecord, Text: card.path + ": state `dropped` and no `dropped_by` naming the record that dropped it"}}
		}
		return nil
	}
	text, _ := value.(string)
	parts := recordID.FindStringSubmatch(text)
	if parts == nil || records[parts[1]] == nil {
		return []Finding{{Rule: RuleDroppedNoRecord, Text: fmt.Sprintf("%s: `dropped_by` (%v) is not the ID of a record of a series in `ids`", card.path, value)}}
	}
	number, _ := strconv.Atoi(parts[2])
	if !records[parts[1]][number] {
		return []Finding{{Rule: RuleDroppedNoRecord, Text: fmt.Sprintf("%s: `dropped_by` names %s, which has no file in the tree", card.path, text)}}
	}
	return nil
}

// dependencyCycles is one finding per cycle of `depends_on` (a strongly connected group of more
// than one card, or a card that depends on itself), its cards in order.
func dependencyCycles(graph map[string][]string) []Finding {
	ids := make([]string, 0, len(graph))
	for id := range graph {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	index := map[string]int{}
	lowest := map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	var found []Finding
	var visit func(id string)
	visit = func(id string) {
		index[id] = len(index)
		lowest[id] = index[id]
		stack = append(stack, id)
		onStack[id] = true
		for _, next := range graph[id] {
			if _, seen := index[next]; !seen {
				visit(next)
				lowest[id] = min(lowest[id], lowest[next])
			} else if onStack[next] {
				lowest[id] = min(lowest[id], index[next])
			}
		}
		if lowest[id] != index[id] {
			return
		}
		var group []string
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[last] = false
			group = append(group, last)
			if last == id {
				break
			}
		}
		if len(group) > 1 || slices.Contains(graph[id], id) {
			sort.Strings(group)
			found = append(found, Finding{Rule: RuleDependsCycle, Text: "`depends_on` goes round in a cycle: " + strings.Join(group, ", ")})
		}
	}
	for _, id := range ids {
		if _, seen := index[id]; !seen {
			visit(id)
		}
	}
	sort.Slice(found, func(left, right int) bool { return found[left].Text < found[right].Text })
	return found
}
