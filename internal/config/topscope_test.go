package config

import "testing"

func TestTopScopeIsTheLastOfTheSelectionOrderElseGate(t *testing.T) {
	cases := []struct {
		name string
		test map[string]any
		want string
	}{
		{"no test section", nil, "gate"},
		{"no selection", map[string]any{"scopes": map[string]any{"x-all": map[string]any{}}}, "gate"},
		{"an empty order", map[string]any{"selection": map[string]any{"order": []any{}}}, "gate"},
		{"an order ending in gate", map[string]any{"selection": map[string]any{"order": []any{"quick", "gate"}}}, "gate"},
		{"an order ending in x-all", map[string]any{"selection": map[string]any{"order": []any{"x-docs", "x-all"}}}, "x-all"},
	}
	for _, each := range cases {
		if got := TopScope(each.test); got != each.want {
			t.Errorf("%s: %q, want %q", each.name, got, each.want)
		}
	}
}
