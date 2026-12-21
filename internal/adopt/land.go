package adopt

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/adopt/jsondoc"
	"github.com/zima-oss/jackstay/internal/adopt/profile"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/install"
)

// The two answers to adopt's one question (docs/design/land.md section 5), recommended first.
const (
	AnswerMergeWhenGreen = "The agent merges when the required checks pass; the paths `land.human_paths` lists need a person (recommended)"
	AnswerPrepare        = "The agent prepares; a person merges."
)

// upgradeSteps are the two pull requests that take a project from jackstay 0.5.x to a schema-3
// file with a `land` section.
var upgradeSteps = []string{
	"the pin and the workflows: `jst adopt --apply --pin` moves adopt.pin to this jackstay and writes the workflows that download it (jackstay.json stays schema 2)",
	"schema 3: on the merged base, `jst adopt --apply` writes jackstay.json with `jackstay_schema` 3 and the `land` section, and the other files",
}

// landSection plans the `land` section (docs/design/land.md section 5) for a jackstay that reads
// schema 3: an existing section gets the keys it lacks, and --autonomy when given; a file that is
// or becomes schema 3 gets the section whole. A schema-2 file of a project upgrading from 0.5.x
// gets it only as the second of two pull requests: after the pin and the workflows that download
// it, which the first step writes as the coming policy needs them (Make decides when the first
// step is done). Whether the project has a policy is decided from its configuration as it is,
// written or inherited; autonomy of a new one is a person's choice. Every other key is filled
// only where the prospective configuration, with the layers this plan adds, lacks it: a profile's
// defaults first, then jackstay's. changed says the pin and the schema must be settled again.
func (planner *planner) landSection(original *jsondoc.Object, chosen *profile.Profile) (changed bool, err error) {
	if install.CompareCore(planner.options.Version, config.Schema3Release) < 0 {
		return false, nil
	}
	if _, present := planner.was("land"); present {
		// The section is there, written or inherited: what it lacks in effect is set, and nothing it
		// has is replaced.
		before := jsondoc.Clone(planner.document)
		current := textOf(planner.eff("land.autonomy"))
		if given := planner.options.Autonomy; given != "" && given != current {
			planner.set("land.autonomy", given)
			planner.note(fmt.Sprintf("land.autonomy changes from %q to %q (--autonomy)", current, given))
		}
		if err := planner.fillLand(); err != nil {
			return false, err
		}
		return !jsondoc.Equal(before, planner.document), planner.noteHumanPaths()
	}
	if planner.existed {
		pin := textOf(planner.was("adopt.pin"))
		if pin != "" && install.CompareCore(strings.TrimPrefix(pin, "v"), config.Schema3Release) < 0 {
			if err := planner.pinStepKeepsSchema(original); err != nil {
				return false, err
			}
			// The workflows this step writes are those the coming policy needs, once they download
			// a jackstay that reads it.
			newPin := textOf(planner.eff("adopt.pin"))
			planner.landComing = install.CompareCore(strings.TrimPrefix(newPin, "v"), config.Schema3Release) >= 0
			planner.upgradeNotes(1)
			return false, nil
		}
		// The upgrade is due by the project's own file, never by a schema this plan would raise: a
		// schema-2 file whose workflows download a pinned jackstay. Without a pin no workflow of
		// jackstay's downloads one yet, so the file moves to schema 3 with this apply's own pin.
		if pin != "" && schemaBelow(original, 3) {
			if !planner.options.landNow {
				// The workflows are those the coming policy needs; Make judges from this whole plan
				// whether step 1 is done, and plans again with landNow if it is. A schema-3 key this
				// apply adds waits for step 2.
				planner.upgrading, planner.landComing = true, true
				planner.deferred = planner.schemaAdded(original)
				return true, nil
			}
			planner.upgradeNotes(2)
		}
	}
	autonomy := planner.options.Autonomy
	if autonomy == "" {
		planner.plan.asksAutonomy = true
		autonomy = planner.options.Offered
		if autonomy == "" {
			autonomy = config.AutonomyMergeWhenGreen
		}
		planner.note(fmt.Sprintf("land.autonomy is a person's choice: --apply asks it at a terminal, or takes --autonomy "+
			"%s|%s (the plan shows %s)", config.AutonomyMergeWhenGreen, config.AutonomyPrepare, autonomy))
	}
	if _, present := planner.eff("land.host"); !present {
		planner.set("land.host", "github")
	}
	planner.set("land.autonomy", autonomy)
	keys := make([]string, 0, len(planner.profileLand))
	for key := range planner.profileLand {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if _, present := planner.eff("land." + key); !present && key != "autonomy" {
			planner.set("land."+key, planner.profileLand[key])
		}
	}
	if err := planner.fillLand(); err != nil {
		return false, err
	}
	return true, planner.noteHumanPaths()
}

// fillLand sets the keys `land` lacks in effect, with their defaults, so the policy says it all. In
// schema 6 the default human_paths names the set `human`, which holds the agent's settings.
func (planner *planner) fillLand() error {
	for _, key := range []string{"host", "method", "checks", "human_paths"} {
		if _, present := planner.eff("land." + key); present {
			continue
		}
		switch {
		case key == "host":
			planner.set("land."+key, "github")
		case key == "method":
			planner.set("land."+key, "squash")
		case key == "human_paths" && config.NamesPathSets(planner.plain):
			if existing, present := planner.eff("paths.sets." + humanSet); present && !samePlain(existing, []any{config.AgentSettingsPath}) {
				return &UsageError{fmt.Sprintf("land.human_paths is new and names the path set `%s` (%s), and `paths.sets.%s` holds "+
					"other globs: write land.human_paths yourself, then run jst adopt again", humanSet, jsonList([]string{config.AgentSettingsPath}), humanSet)}
			}
			// Written into the file even when a layer below has it: the file names the set.
			if !planner.ownsSet(humanSet) {
				planner.writeSet(humanSet, []string{config.AgentSettingsPath})
			}
			planner.set("land."+key, []any{humanSet})
		case key == "human_paths":
			planner.set("land."+key, []any{config.AgentSettingsPath})
		default:
			planner.set("land."+key, []any{})
		}
	}
	return nil
}

// noteHumanPaths says when land.human_paths, as in effect after this plan's edits, leaves the
// agent's own settings out.
func (planner *planner) noteHumanPaths() error {
	if err := planner.effective(); err != nil {
		return err
	}
	land, _ := planner.plain.Land()
	if !slices.Contains(land.HumanPaths, config.AgentSettingsPath) {
		planner.note(config.HumanPathsNote)
	}
	return nil
}

// upgradeNotes say the steps of the upgrade in order and which one is due.
func (planner *planner) upgradeNotes(due int) {
	for index, step := range upgradeSteps {
		state := "to come"
		switch {
		case index+1 < due:
			state = "done"
		case index+1 == due:
			state = "due"
		}
		planner.note(fmt.Sprintf("upgrade to the land section, step %d of %d (%s): %s", index+1, len(upgradeSteps), state, step))
	}
}

// schemaAdded are the keys needing a newer schema (3 to 6) that this plan adds to the project's
// file as written.
func (planner *planner) schemaAdded(original *jsondoc.Object) []string {
	plainOriginal := config.Config(jsondoc.ToPlain(original).(map[string]any))
	var added []string
	for _, keys := range []func(config.Config) []string{config.Schema3Keys, config.Schema4Keys, config.Schema5Keys, config.Schema6Keys} {
		before := keys(plainOriginal)
		for _, key := range keys(planner.own) {
			if !slices.Contains(before, key) && !slices.Contains(added, key) {
				added = append(added, key)
			}
		}
	}
	return added
}

// schemaWaits refuses a key needing a newer schema before the upgrade's second step: the 0.5.x the
// workflows still download would refuse the file (adopt.profile_sha256 from --profile-sha256, say).
func schemaWaits(added []string) error {
	return &UsageError{fmt.Sprintf("the upgrade's step 1 of %d keeps jackstay.json at its schema, and this apply would add `%s`, "+
		"which needs a newer one: leave it out now (record the profile digest in step 2, or after the upgrade)",
		len(upgradeSteps), strings.Join(added, "`, `"))}
}

// pinStepKeepsSchema refuses a first step that would change jackstay.json's schema in any way: a
// key that needs a newer one, or a move of `jackstay_schema` itself.
func (planner *planner) pinStepKeepsSchema(original *jsondoc.Object) error {
	if added := planner.schemaAdded(original); len(added) > 0 {
		return schemaWaits(added)
	}
	before, _ := original.Get("jackstay_schema")
	after, _ := planner.document.Get("jackstay_schema")
	if fmt.Sprint(before) != fmt.Sprint(after) {
		return &UsageError{fmt.Sprintf("the upgrade's step 1 of %d keeps jackstay.json at schema %v, and this apply would make it %v",
			len(upgradeSteps), before, after)}
	}
	return nil
}

// pinStep says this plan is the upgrade's first step, the pin and the workflows alone, in which
// jackstay.json keeps its schema: an existing file with no `land` in effect, pinned to a jackstay
// before 0.6.0, or pinned at all while below schema 3 and before the second step.
func (planner *planner) pinStep(original *jsondoc.Object) bool {
	if _, present := planner.effectiveOriginal["land"]; present || !planner.existed ||
		install.CompareCore(planner.options.Version, config.Schema3Release) < 0 {
		return false
	}
	pin := textOf(planner.was("adopt.pin"))
	return pin != "" && (install.CompareCore(strings.TrimPrefix(pin, "v"), config.Schema3Release) < 0 ||
		schemaBelow(original, 3) && !planner.options.landNow)
}

// ConfirmWorkflows is the exception by which a person confirms that no workflow the project keeps
// (its own, or kept by an exception) still downloads a jackstay older than 0.6.0, directly or
// through a script or an action: jackstay does not read those files to find out.
const ConfirmWorkflows = "upgrade:workflows"

// stepOneLeft is what keeps the upgrade's first step from being done, read from a whole plan with
// its settlements and exceptions: a managed workflow still to write or settle (pending), and any
// workflow the project keeps while nobody has confirmed them with the exception ConfirmWorkflows
// (a blocker naming them).
func (planner *planner) stepOneLeft(confirmed bool) (pending bool, blockers []string) {
	for _, change := range planner.plan.Changes {
		pending = pending || strings.HasPrefix(change.ID, "workflow:")
	}
	for _, conflict := range planner.plan.Conflicts {
		pending = pending || strings.HasPrefix(conflict.ID, "workflow:") || strings.HasPrefix(conflict.ID, "link:"+workflowsDir+"/")
	}
	if len(planner.retained) > 0 && !confirmed {
		kept := slices.Clone(planner.retained)
		slices.Sort(kept)
		blockers = append(blockers, fmt.Sprintf("step 2 is not offered: the project keeps %s, which jst adopt does not manage; "+
			"once you have checked that none still downloads a jackstay older than %s (directly, or through a script or an action), "+
			"confirm it in jackstay.json: \"adopt\": {\"exceptions\": {\"%s\": \"<what you checked>\"}}",
			strings.Join(kept, ", "), config.Schema3Release, ConfirmWorkflows))
	}
	return pending, blockers
}

// AsksAutonomy says the plan writes a new `land` section whose autonomy nobody chose: --apply asks a
// person at a terminal, or needs --autonomy.
func (plan *Plan) AsksAutonomy() bool { return plan.asksAutonomy }

// AskAutonomy asks the person at the terminal adopt's one question and returns the value chosen.
// first is offered first and taken on an empty answer ("": merge-when-green, the recommended one).
func AskAutonomy(input *bufio.Reader, output io.Writer, first string) (string, error) {
	options := []string{config.AutonomyMergeWhenGreen, config.AutonomyPrepare}
	if first == config.AutonomyPrepare {
		options = []string{config.AutonomyPrepare, config.AutonomyMergeWhenGreen}
	}
	answers := map[string]string{config.AutonomyMergeWhenGreen: AnswerMergeWhenGreen, config.AutonomyPrepare: AnswerPrepare}
	fmt.Fprintln(output, "Who merges this project's changes (land.autonomy)?")
	for index, option := range options {
		fmt.Fprintf(output, "  %d) %s\n", index+1, answers[option])
	}
	for {
		fmt.Fprint(output, "Answer [1]: ")
		line, err := input.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		switch answer {
		case "", "1":
			if answer == "" && err != nil {
				return "", errors.New("no answer: standard input ended")
			}
			return options[0], nil
		case "2":
			return options[1], nil
		case config.AutonomyMergeWhenGreen, config.AutonomyPrepare:
			return answer, nil
		}
		if err != nil {
			return "", errors.New("no answer: standard input ended")
		}
		fmt.Fprintln(output, "Answer 1 or 2.")
	}
}

// machineFile is where `jst setup` keeps this machine's answers, under `<jackstay home>/.all`.
const machineFile = "setup.json"

// machineSettings are this machine's answers to `jst setup`'s questions.
type machineSettings struct {
	LandAutonomy string `json:"land_autonomy,omitempty"`
}

func machinePath() (string, error) { return homedir.SharedPath(machineFile) }

// MachineAutonomy is the answer `jst setup` kept for this machine ("": none yet), which adopt offers
// first; the project's file decides.
func MachineAutonomy() (string, error) {
	path, err := machinePath()
	if err != nil {
		return "", err
	}
	data, err := durable.ReadLimited(path, 1<<16)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var settings machineSettings
	if err := json.Unmarshal(data, &settings); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	switch settings.LandAutonomy {
	case "", config.AutonomyMergeWhenGreen, config.AutonomyPrepare:
		return settings.LandAutonomy, nil
	}
	return "", fmt.Errorf("%s: land_autonomy must be %q or %q: %q", path, config.AutonomyMergeWhenGreen, config.AutonomyPrepare, settings.LandAutonomy)
}

// SaveMachineAutonomy keeps value as this machine's answer.
func SaveMachineAutonomy(value string) error {
	if value != config.AutonomyMergeWhenGreen && value != config.AutonomyPrepare {
		return fmt.Errorf("land autonomy must be %q or %q: %q", config.AutonomyMergeWhenGreen, config.AutonomyPrepare, value)
	}
	path, err := machinePath()
	if err != nil {
		return err
	}
	return durable.Update(context.Background(), path, 0o600, 1<<16, func(current []byte) ([]byte, error) {
		members := map[string]any{}
		if len(current) > 0 {
			if err := json.Unmarshal(current, &members); err != nil {
				return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
			}
		}
		members["land_autonomy"] = value
		data, err := json.MarshalIndent(members, "", "  ")
		return append(data, '\n'), err
	})
}
