package version

import "testing"

func TestPinNote(t *testing.T) {
	for name, each := range map[string]struct{ installed, pin, want string }{
		"no pin":     {"0.6.1", "", ""},
		"same":       {"0.6.1", "v0.6.1", ""},
		"same, no v": {"0.6.1", "0.6.1", ""},
		"installed newer": {"0.6.1", "v0.6.0",
			"installed 0.6.1, pinned v0.6.0: behaviour follows the installed release; the pin governs what jst adopt writes"},
		"installed older": {"0.6.0", "v0.6.1",
			"installed 0.6.0, pinned v0.6.1: behaviour follows the installed release; the pin governs what jst adopt writes"},
	} {
		if got := PinNote(each.installed, each.pin); got != each.want {
			t.Errorf("%s: %q, want %q", name, got, each.want)
		}
	}
}
