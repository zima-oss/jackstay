//go:build integration

package scopes

import (
	"strings"
	"testing"
)

// The top scope is the last of `order`, whatever its name: an unmatched path or an empty range
// selects the top.
func TestSelectionTopIsTheLastOfOrder(t *testing.T) {
	w := newWorld(t, topSection(), nil)
	w.expectStatus(w.jst("plan", "auto", "--base", "main"), 0)
	if !strings.Contains(w.stdout.String(), "selection: scope=x-all") || !strings.Contains(w.stdout.String(), "no changed path -> x-all") {
		t.Fatalf("an empty range does not select the top: %s", w.stdout.String())
	}
	w.repo.Commit("change", map[string]string{"assets/logo.txt": "image\n"})
	w.expectStatus(w.jst("plan", "auto", "--base", "main"), 0)
	if !strings.Contains(w.stdout.String(), "selection: scope=x-all") || !strings.Contains(w.stdout.String(), "unmatched: assets/logo.txt -> x-all") {
		t.Fatalf("an unmatched path does not select the top: %s", w.stdout.String())
	}
	w.expectStatus(w.jst("auto", "--base", "main"), 0)
	if got := w.lastRecord("run").Text("scope"); got != "x-all" {
		t.Fatalf("ran scope %q, want x-all", got)
	}
}
