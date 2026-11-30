package version

import "strings"

// PinNote says that the installed release differs from a project's `adopt.pin`, or "" when there
// is no pin or it names the installed release (with or without the leading `v`). It is a note, not
// a failure: the installed release decides how jst behaves, and the pin only governs what
// `jst adopt` writes.
func PinNote(installed, pin string) string {
	if pin == "" || strings.TrimPrefix(pin, "v") == strings.TrimPrefix(installed, "v") {
		return ""
	}
	return "installed " + strings.TrimPrefix(installed, "v") + ", pinned " + pin +
		": behaviour follows the installed release; the pin governs what jst adopt writes"
}
