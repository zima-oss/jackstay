package adopt

import (
	"encoding/json"
	"strings"

	"github.com/zima-oss/jackstay/internal/adopt/jsondoc"
	"github.com/zima-oss/jackstay/internal/adopt/profile"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/install"
)

// readsSchema6 says jackstay `release` (X.Y.Z, a leading v allowed) reads "jackstay_schema": 6. The
// schema-6 step compares a version with config.Schema6Release only here, for this binary and for
// the pin alike; a release candidate counts as its release (install.CompareCore).
func readsSchema6(release string) bool {
	return install.CompareCore(strings.TrimPrefix(release, "v"), config.Schema6Release) >= 0
}

// targetsSchema6 says the prospective file will have schema 6: this jackstay writes it, the file is
// below 6 and outside the upgrade's pin-only step, and either the file or the profile's defaults
// bring a key that needs 6, or the pin reads 6 and the file is new or `--pin` moves the pin.
func (planner *planner) targetsSchema6(original *jsondoc.Object, chosen *profile.Profile) bool {
	if !schemaBelow(original, 6) || !readsSchema6(planner.options.Version) || planner.pinStep(original) {
		return false
	}
	keys := config.Schema6Keys(config.Config(jsondoc.ToPlain(original).(map[string]any)))
	if chosen != nil {
		keys = append(keys, config.Schema6Keys(config.Config(chosen.Defaults))...)
	}
	if len(keys) > 0 {
		return true
	}
	pin := textOf(planner.was("adopt.pin"))
	if planner.options.Pin {
		pin = "v" + planner.options.Version
	}
	return (pin == "" || readsSchema6(pin)) && (!planner.existed || planner.options.Pin)
}

// toSchema6 moves the prospective file to schema 6 when the plan targets it (after toSchema5, which
// brings a file below 5 there first). A schema-5 file that stays at 5 while its pin reads 6 is told
// how to move it.
func (planner *planner) toSchema6(original *jsondoc.Object) {
	if !schemaBelow(original, 6) || !readsSchema6(planner.options.Version) || planner.pinStep(original) {
		return
	}
	if schemaBelow(planner.document, 6) && planner.target >= 6 {
		planner.document.Set("jackstay_schema", json.Number("6"))
		return
	}
	pin := textOf(planner.eff("adopt.pin"))
	if planner.existed && !schemaBelow(planner.document, 5) && schemaBelow(planner.document, 6) && (pin == "" || readsSchema6(pin)) {
		planner.noteOnce("jackstay.json is schema 5: jackstay " + config.Schema6Release + " reads schema 6; " +
			"`jst adopt --apply --pin` moves it (docs/guide/upgrading.md)")
	}
}
