package config

// GateScope is the scope named `gate` in jackstay's scope vocabulary (W-012): the whole check a
// project declares, and the top scope where `test.selection` names none.
const GateScope = "gate"

// TopScope is the strictest scope of a `test` section: the last entry of `test.selection.order`,
// or `gate` when the section has no selection order. A project's own order overrides the name.
func TopScope(test map[string]any) string {
	selection, _ := test["selection"].(map[string]any)
	order, _ := selection["order"].([]any)
	if len(order) == 0 {
		return GateScope
	}
	if last, _ := order[len(order)-1].(string); last != "" {
		return last
	}
	return GateScope
}
