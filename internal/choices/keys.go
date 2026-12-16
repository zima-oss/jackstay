package choices

import (
	"strings"

	"github.com/zima-oss/jackstay/internal/adopt/jsondoc"
)

// reviewUse is `review.use`: the reviewers `jst review` runs without --reviewer.
type reviewUse struct{}

func (reviewUse) Name() string { return "review.use" }

func (reviewUse) Read(document *jsondoc.Object) (string, bool) {
	review := document.Object("review")
	if review == nil {
		return "", false
	}
	raw, present := review.Get("use")
	list, isList := raw.([]any)
	if !present || !isList {
		return "", false
	}
	// An empty list is a choice too: every run names its reviewer.
	names := make([]string, 0, len(list))
	for _, item := range list {
		name, _ := item.(string)
		names = append(names, name)
	}
	return strings.Join(names, ","), true
}

func (reviewUse) Edits(_ *jsondoc.Object, value string) []Edit {
	names := []any{}
	for _, name := range strings.Split(value, ",") {
		names = append(names, name)
	}
	return []Edit{{Path: []string{"review", "use"}, Value: names}}
}

// chatEnabled is `chat.enabled`, written either way so the answer is kept. The chat section needs
// schema 3 and a pin of 0.6.0 or later; adopt does not ask it of an older pin. Off also turns off
// every engine integration enabled in effect, written or inherited, which needs chat on.
type chatEnabled struct{}

func (chatEnabled) Name() string { return "chat.enabled" }

func (chatEnabled) Read(document *jsondoc.Object) (string, bool) {
	chat := document.Object("chat")
	if chat == nil {
		return "", false
	}
	raw, present := chat.Get("enabled")
	if !present {
		return "", false
	}
	if raw == true {
		return "on", true
	}
	return "off", true
}

// chatIntegrations are the engine integrations under `chat`, each with its own `enabled`.
var chatIntegrations = []string{"codex_bridge", "claude_code"}

func (chatEnabled) Edits(effective *jsondoc.Object, value string) []Edit {
	edits := []Edit{{Path: []string{"chat", "enabled"}, Value: value == "on"}}
	if value == "on" {
		return edits
	}
	chat := effective.Object("chat")
	for _, integration := range chatIntegrations {
		if chat == nil {
			break
		}
		if engine := chat.Object(integration); engine != nil {
			if enabled, _ := engine.Get("enabled"); enabled == true {
				edits = append(edits, Edit{Path: []string{"chat", integration, "enabled"}, Value: false})
			}
		}
	}
	return edits
}
