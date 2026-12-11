package tui

import "testing"

func TestPromptBackspaceRemovesAWholeCharacter(t *testing.T) {
	m := openEnvValuePrompt(t, envModel(t, newFixture(t)), 0)
	for _, r := range "aé" {
		m = update(t, m, press(string(r)))
	}
	m = update(t, m, press("backspace"))
	if m.input != "a" {
		t.Errorf("input = %q, want %q", m.input, "a")
	}
}
