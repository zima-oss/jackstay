package adopt

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/choices"
	"github.com/zima-oss/jackstay/internal/config"
)

func TestAdoptAsksOnlyWhatTheProjectDoesNotSettle(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 3, "project": "p", "review": {"use": ["claude-code"]}, "land": {"autonomy": "prepare"}}`})
	options := optionsFor(root)
	options.Version = "0.6.0"
	var asked []string
	options.Defaults = choices.Defaults{"chat": "on"}
	options.Ask = func(question choices.Question, offered string) (string, error) {
		asked = append(asked, question.ID+"="+offered)
		return "off", nil
	}
	made := apply(t, options)
	if strings.Join(asked, " ") != "chat=on" {
		t.Fatalf("asked %v: the project's reviewer was asked again, or the machine default was not offered", asked)
	}
	if len(made.Choices) != 2 || made.Choices[0].Value != "claude-code" || made.Choices[0].From != "this project's jackstay.json" ||
		made.Choices[1].Value != "off" || made.Choices[1].From != "asked" || !made.Choices[1].Written {
		t.Fatalf("choices %+v", made.Choices)
	}
	settings, err := os.ReadFile(filepath.Join(root, "jackstay.json"))
	if err != nil || !strings.Contains(string(settings), `"enabled": false`) {
		t.Fatalf("the chat answer was not kept: %s %v", settings, err)
	}
	asked = nil
	again := apply(t, options)
	if len(asked) != 0 || again.Choices[1].From != "this project's jackstay.json" {
		t.Fatalf("a second apply asked %v again: %+v", asked, again.Choices)
	}
}

func TestAnOlderPinIsNotAskedAboutChat(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p", "adopt": {"pin": "v0.5.11"}}`})
	options := optionsFor(root)
	options.Ask = func(question choices.Question, _ string) (string, error) {
		if question.ID == "chat" {
			t.Fatal("chat was asked of a project pinned to 0.5.11")
		}
		return question.Recommended(), nil
	}
	made := apply(t, options)
	if chat := made.Choices[1]; chat.Written || !strings.Contains(chat.From, "asked by the first apply after jackstay.json is schema 3") {
		t.Fatalf("chat %+v", chat)
	}
}

func TestAnEmptyReviewerListIsTheProjectsChoice(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p", "review": {"use": []}}`})
	made := plan(t, optionsFor(root))
	if made.Choices[0].From != "this project's jackstay.json" || made.Choices[0].Value != "" {
		t.Fatalf("an empty review.use is the project's choice: %+v", made.Choices[0])
	}
}

func TestAProfileValueIsNamedAsTheProfilesAndNotAsked(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p"}`})
	exampleProfile(t, root, `{"review": {"use": ["claude-code"]}}`, nil)
	options := optionsFor(root)
	options.Profile = "profiles/profile.json"
	options.Ask = func(question choices.Question, offered string) (string, error) {
		if question.ID == "reviewer" {
			t.Fatal("the profile's reviewer was asked again")
		}
		return question.Recommended(), nil
	}
	made := plan(t, options)
	if made.Choices[0].From != "the profile's defaults" || made.Choices[0].Value != "claude-code" {
		t.Fatalf("reviewer %+v", made.Choices[0])
	}
}

func TestThePlanNamesTheValueThatAppliesNotTheMachineOffer(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p"}`})
	options := optionsFor(root)
	options.Defaults = choices.Defaults{"reviewer": "claude-code"}
	reviewer := plan(t, options).Choices[0]
	if reviewer.Value != "codex" || reviewer.Written || !strings.Contains(reviewer.From, "codex applies while review.use is absent") ||
		!strings.Contains(reviewer.From, "offers claude-code (this machine's default (jst setup))") {
		t.Fatalf("reviewer %+v", reviewer)
	}
}

func TestChatIsNotAskedWhenThisApplyWritesAnOlderPin(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p"}`})
	exampleProfile(t, root, `{}`, map[string]string{"check": "name: check\njobs: {}\n# @@jackstay_version@@\n"})
	options := optionsFor(root)
	options.Profile = "profiles/profile.json"
	options.Ask = func(question choices.Question, _ string) (string, error) {
		if question.ID == "chat" {
			t.Fatal("chat was asked although this apply pins 0.5.0")
		}
		return question.Recommended(), nil
	}
	made := plan(t, options)
	if chat := made.Choices[1]; chat.Written || !strings.Contains(chat.From, "asked by the first apply after jackstay.json is schema 3") {
		t.Fatalf("chat %+v", chat)
	}
}

func TestAdoptWritesAnAnswerGivenAndSaysWhatAppliesWithoutOne(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 3, "project": "p", "land": {"autonomy": "prepare"}}`})
	options := optionsFor(root)
	options.Version = "0.6.0"
	options.Answers = map[string]string{"reviewer": "codex,claude-code"}
	made := apply(t, options)
	settings, err := os.ReadFile(filepath.Join(root, "jackstay.json"))
	if err != nil || !strings.Contains(string(settings), `"use": [`) || !strings.Contains(string(settings), `"claude-code"`) {
		t.Fatalf("review.use not written: %s %v", settings, err)
	}
	chat := made.Choices[1]
	if chat.Written || chat.Value != "off" || !strings.Contains(chat.From, "jst adopt --apply --chat VALUE") {
		t.Fatalf("chat without an answer or a terminal: %+v", chat)
	}
	var text bytes.Buffer
	writeText(&text, made)
	if !strings.Contains(text.String(), "reviewer") || !strings.Contains(text.String(), "review.use = codex,claude-code: --reviewer") {
		t.Fatalf("the plan does not show the choices:\n%s", &text)
	}
}

func TestAnAnswerOutsideTheOptionsIsAUsageError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"--reviewer", "gpt"}, nil, &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "codex, claude-code, codex,claude-code") {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
}

// An answer that adds a section a pinned workflow waits for is in place before the pin is chosen.
func TestAnAnswerThatEnablesAWorkflowGetsItsPin(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p"}`})
	exampleProfile(t, root, `{}`, map[string]string{"review-check": "name: review\njobs: {}\n# @@jackstay_version@@\n"})
	profileText := read(t, root, "profiles/profile.json")
	profileText = strings.Replace(profileText, `"review-check": {"file": "review-check.yml"}`, `"review-check": {"file": "review-check.yml", "when": ["review"]}`, 1)
	if err := os.WriteFile(filepath.Join(root, "profiles", "profile.json"), []byte(profileText), 0o600); err != nil {
		t.Fatal(err)
	}
	options := optionsFor(root)
	options.Profile = "profiles/profile.json"
	options.Answers = map[string]string{"reviewer": "claude-code"}
	apply(t, options)
	if text := read(t, root, "jackstay.json"); !strings.Contains(text, `"pin": "v0.5.0"`) {
		t.Fatalf("no pin for the workflow the answer enabled:\n%s", text)
	}
}

// Chat, a schema-3 key, is asked only of a file that is schema 3 already or becomes it: not in the
// upgrade's first step, where a --chat is refused, and in its second step, which writes schema 3.
func TestChatWaitsForTheUpgradesSchemaStep(t *testing.T) {
	root := project(t, map[string]string{"jackstay.json": `{"jackstay_schema": 2, "project": "p", "adopt": {"pin": "v0.5.11"}}`,
		".claude/settings.json": projectsSettings, "CLAUDE.md": "@AGENTS.md\n"})
	options := optionsFor(root)
	options.Version, options.Pin = "0.6.0", true
	options.Answers = map[string]string{"chat": "on"}
	if _, err := Make(options); err == nil || !strings.Contains(err.Error(), "--chat: chat.enabled is a schema-3 key, and jackstay.json is not schema 3 yet") {
		t.Fatalf("--chat in the upgrade's first step: %v", err)
	}
	options.Answers = nil
	options.Ask = func(question choices.Question, _ string) (string, error) {
		if question.ID == "chat" {
			t.Fatal("chat was asked in the upgrade's first step")
		}
		return question.Recommended(), nil
	}
	made := apply(t, options)
	if chat := made.Choices[1]; chat.Written || !strings.Contains(chat.From, "asked by the first apply after jackstay.json is schema 3") {
		t.Fatalf("chat %+v", chat)
	}
	if text := read(t, root, "jackstay.json"); strings.Contains(text, `"chat"`) || !strings.Contains(text, `"pin": "v0.6.0"`) {
		t.Fatalf("step 1 wrote:\n%s", text)
	}
	asked := false
	options.Pin, options.Autonomy = false, config.AutonomyPrepare
	options.Ask = func(question choices.Question, _ string) (string, error) {
		asked = asked || question.ID == "chat"
		return question.Recommended(), nil
	}
	apply(t, options)
	if text := read(t, root, "jackstay.json"); !asked || !strings.Contains(text, `"chat"`) || !strings.Contains(text, `"jackstay_schema": 3`) {
		t.Fatalf("step 2: asked %v, wrote:\n%s", asked, text)
	}
}

// With conflicts left nothing is written, so nothing is asked: the answers would be lost.
func TestNothingIsAskedOfAPlanWithConflicts(t *testing.T) {
	root := project(t, map[string]string{
		"jackstay.json": `{"jackstay_schema": 3, "project": "p"}`,
		"AGENTS.md":     "<!-- jackstay-adopt: begin agents-block sha256:000000000000 -->\nno end\n",
	})
	code, stdout, stderr := runIn(t, true, "\n\n\n", "--apply", root)
	if code != 1 || strings.Contains(stdout, "Which reviewer runs") || strings.Contains(stdout, "Who merges") {
		t.Fatalf("exit %d, asked with conflicts left:\n%s%s", code, stdout, stderr)
	}
}
