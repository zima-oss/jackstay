package hosting

import "slices"

// RequiredChecks are the checks a merge needs (docs/design/land.md section 4): the base's rules'
// and those listed (`land.checks` in the base's file), never fewer. gate is "" when they make CI a
// gate; else why they do not (the rules require none, or cannot be read and none are listed).
// `jst land` and `jst checks` both judge by them.
func RequiredChecks(rules Rules, listed []string) ([]RequiredCheck, string) {
	var required []RequiredCheck
	if rules.ChecksRead {
		required = append(required, rules.Required...)
	}
	for _, name := range listed {
		if !slices.ContainsFunc(required, func(check RequiredCheck) bool { return check.Name == name }) {
			required = append(required, RequiredCheck{Name: name})
		}
	}
	switch {
	case len(required) > 0:
		return required, ""
	case !rules.ChecksRead:
		unread := rules.Unread
		if unread == "" {
			unread = "the host did not say"
		}
		return nil, "the base's rules cannot be read (" + unread + ") and `land.checks` lists none"
	default:
		return nil, "the base's rules require no check and `land.checks` lists none"
	}
}

// Verdict is a change's checks judged.
type Verdict struct {
	Pending  []string // required, not settled or not registered yet
	Missing  []string // the part of Pending not registered yet, each as "name (not registered yet)"
	Failed   []Check  // required, failed or cancelled
	Passed   int      // required, passed or skipped
	Reported []Check  // not required, and failed, cancelled or pending: said, never waited for
	OnMerge  bool     // the required checks were judged on the test merge
}

// Judge judges checks against the required ones. Each required check must pass or be skipped on
// the commit the host judges: the test merge once it has results, else the head. With none
// required (no gate), every check is waited for and reported, and none blocks.
func Judge(checks []Check, required []RequiredCheck) Verdict {
	var judged Verdict
	judged.OnMerge = slices.ContainsFunc(checks, func(check Check) bool { return check.OnTestMerge })
	if len(required) == 0 {
		for _, check := range checks {
			switch {
			case !check.State.Settled():
				judged.Pending = append(judged.Pending, check.Name)
			case check.State == Fail || check.State == Cancelled:
				judged.Reported = append(judged.Reported, check)
			default:
				judged.Passed++
			}
		}
		return judged
	}
	// A row counts as required when any requirement names it; each requirement is judged on every
	// row that satisfies it (rulesets and classic protection may require one name twice, once with
	// an app and once without).
	for _, check := range checks {
		if !slices.ContainsFunc(required, func(wanted RequiredCheck) bool { return wanted.SatisfiedBy(check) }) &&
			check.State != Pass && check.State != Skipped {
			judged.Reported = append(judged.Reported, check)
		}
	}
	for _, wanted := range required {
		var matching []Check
		for _, check := range checks {
			if wanted.SatisfiedBy(check) && check.OnTestMerge == judged.OnMerge {
				matching = append(matching, check)
			}
		}
		failed := slices.IndexFunc(matching, func(check Check) bool {
			return check.State == Fail || check.State == Cancelled
		})
		switch {
		case len(matching) == 0:
			missing := wanted.String() + " (not registered yet)"
			judged.Pending = append(judged.Pending, missing)
			judged.Missing = append(judged.Missing, missing)
		case failed >= 0:
			if !slices.ContainsFunc(judged.Failed, func(seen Check) bool { return seen == matching[failed] }) {
				judged.Failed = append(judged.Failed, matching[failed])
			}
		case slices.ContainsFunc(matching, func(check Check) bool { return !check.State.Settled() }):
			judged.Pending = append(judged.Pending, wanted.String())
		default:
			judged.Passed++
		}
	}
	return judged
}
