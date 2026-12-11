package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atavares-klaviyo/pass-vault/internal/mapping"
	"github.com/atavares-klaviyo/pass-vault/internal/syncer"
)

var spaceKey = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}

// envModel opens the Env tab over alpha, beta and zeta (unmapped).
func envModel(t *testing.T, f *fixture) Model {
	t.Helper()
	for _, name := range []string{"alpha", "beta", "zeta"} {
		f.env.Insert(t, name, name+"-value")
	}
	m := f.loadModel(t)
	m.active = viewEnv
	return m
}

func findSecret(t *testing.T, f *fixture, pass string) (mapping.Secret, bool) {
	t.Helper()
	mapped, err := f.deps.Mapping()
	if err != nil {
		t.Fatal(err)
	}
	return mapped.Find(pass)
}

// runKey presses a key and applies the resulting command message.
func runKey(t *testing.T, m Model, msg tea.KeyPressMsg) Model {
	t.Helper()
	next, cmd := m.Update(msg)
	m = next.(Model)
	if cmd != nil {
		m = update(t, m, cmd())
	}
	return update(t, m, loadCmd(m.deps)())
}

// typeAndReload submits the prompt text, then reloads the mapping.
func typeAndReload(t *testing.T, m Model, text string) Model {
	t.Helper()
	m = typeKeys(t, m, text)
	return update(t, m, loadCmd(m.deps)())
}

func clearInput(m Model) Model {
	m.input = ""
	return m
}

func TestEnvAddOnUnmappedEntryAppendsLocalTable(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = update(t, update(t, m, press("j")), press("j"))
	m = update(t, m, press("a"))
	if m.prompt != promptEnvName {
		t.Fatalf("prompt = %v, want promptEnvName", m.prompt)
	}
	m = typeKeys(t, m, "zeta_key")
	secret, ok := findSecret(t, f, "zeta")
	if !ok || secret.Env != "ZETA_KEY" || secret.Ref != "" {
		t.Fatalf("secret = %+v, ok=%v; want local ZETA_KEY", secret, ok)
	}
	if m.notice != "env ZETA_KEY set on zeta" {
		t.Errorf("notice = %q", m.notice)
	}
}

func TestEnvAddOnAlphaRenamesAndKeepsRef(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = update(t, m, press("a"))
	if m.input != "ALPHA_KEY" {
		t.Fatalf("input = %q, want prefilled ALPHA_KEY", m.input)
	}
	m = clearInput(m)
	typeKeys(t, m, "RENAMED_KEY")
	secret, _ := findSecret(t, f, "alpha")
	if secret.Env != "RENAMED_KEY" || secret.Ref != "op://Private/Alpha/credential" {
		t.Fatalf("secret = %+v", secret)
	}
}

func TestEnvAddEmptyLeavesEnvUnchanged(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = update(t, m, press("a"))
	m = typeKeys(t, clearInput(m), "")
	if m.notice != "env unchanged" {
		t.Errorf("notice = %q", m.notice)
	}
	if secret, _ := findSecret(t, f, "alpha"); secret.Env != "ALPHA_KEY" {
		t.Errorf("env = %q, want ALPHA_KEY", secret.Env)
	}
}

func TestEnvSpaceTogglesEnabled(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = runKey(t, m, spaceKey)
	if secret, _ := findSecret(t, f, "alpha"); secret.IsEnabled() {
		t.Fatal("first space must turn alpha off")
	}
	if m.notice != "env ALPHA_KEY off" {
		t.Errorf("notice = %q", m.notice)
	}
	runKey(t, m, spaceKey)
	if secret, _ := findSecret(t, f, "alpha"); !secret.IsEnabled() {
		t.Fatal("second space must turn alpha on")
	}
}

func TestEnvSpaceAndRemoveOnEntryWithoutEnvShowNotice(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{spaceKey, press("d")} {
		f := newFixture(t)
		m := envModel(t, f)
		m = update(t, m, press("j"))
		before, err := os.ReadFile(f.deps.MappingPath)
		if err != nil {
			t.Fatal(err)
		}
		m = runKey(t, m, key)
		if m.notice != "no env var on beta; press a to add" {
			t.Errorf("notice = %q", m.notice)
		}
		if m.prompt != promptNone {
			t.Errorf("prompt = %v, want none", m.prompt)
		}
		after, _ := os.ReadFile(f.deps.MappingPath)
		if string(before) != string(after) {
			t.Errorf("mapping file changed:\n%s", after)
		}
	}
}

func TestEnvRemoveWrongNameKeepsEnv(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = update(t, m, press("d"))
	if m.prompt != promptEnvRemove {
		t.Fatalf("prompt = %v, want promptEnvRemove", m.prompt)
	}
	m = typeKeys(t, m, "WRONG")
	if m.notice != "name did not match; env kept" {
		t.Errorf("notice = %q", m.notice)
	}
	if secret, _ := findSecret(t, f, "alpha"); secret.Env != "ALPHA_KEY" {
		t.Errorf("env = %q, want kept", secret.Env)
	}
}

func TestEnvRemoveClearsEnvButKeepsRefTable(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = update(t, m, press("d"))
	m = typeKeys(t, m, "ALPHA_KEY")
	secret, ok := findSecret(t, f, "alpha")
	if !ok || secret.Env != "" || secret.Ref != "op://Private/Alpha/credential" {
		t.Fatalf("secret = %+v, ok=%v", secret, ok)
	}
}

func TestEnvRemoveOnLocalEntryRemovesTable(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = update(t, update(t, m, press("j")), press("j"))
	m = typeAndReload(t, update(t, m, press("a")), "ZETA_KEY")
	m = typeKeys(t, update(t, m, press("d")), "ZETA_KEY")
	if _, ok := findSecret(t, f, "zeta"); ok {
		t.Fatal("local table must be removed")
	}
	if m.notice != "env ZETA_KEY removed" {
		t.Errorf("notice = %q", m.notice)
	}
}

func TestEnvTabRendersRowsAndFooter(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = runKey(t, m, spaceKey)
	view := viewText(m)
	for _, want := range []string{"Env vars", "ENTRY", "STATE", "SOURCE", "alpha", "ALPHA_KEY", "global",
		"1Password", "local", "—", "add/rename env", "on/off", "remove env"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
}

func TestEnvCursorStaysInRangeWhenRowsShrink(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m.envCursor = 2
	m = update(t, m, loadedMsg{vaultNames: []string{"alpha"}, rows: m.rows[:1]})
	if m.envCursor != 0 {
		t.Fatalf("envCursor = %d, want 0 after rows shrink to 1", m.envCursor)
	}
}

func TestEnvListsLocalEntryWithoutPassFileAndHidesMissingOrphans(t *testing.T) {
	f := newFixture(t)
	writeMapping(t, f.deps.MappingPath, testMapping+"\n[[secret]]\npass = \"notes/wfi\"\nenv = \"WIFI\"\n")
	f.state.Entries["gone"] = syncer.EntryState{Tag: "sync-1"}
	m := envModel(t, f)
	text := viewText(m)
	if !strings.Contains(text, "notes/wfi") {
		t.Fatalf("local entry without a pass file must be listed:\n%s", text)
	}
	if strings.Contains(text, "gone") {
		t.Fatalf("entry in neither vault nor mapping must not be listed:\n%s", text)
	}
}

func TestEnvPromptKeepsTargetWhenRowsChange(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = update(t, m, press("a"))
	m = clearInput(m)
	f.env.Insert(t, "aaa", "aaa-value")
	m = update(t, m, loadCmd(f.deps)())
	m = typeKeys(t, m, "ALPHA_RENAMED")
	if secret, _ := findSecret(t, f, "alpha"); secret.Env != "ALPHA_RENAMED" {
		t.Fatalf("alpha env = %q; the prompt changed target after a reload", secret.Env)
	}
	if _, ok := findSecret(t, f, "aaa"); ok {
		t.Fatal("aaa must not get the env name")
	}
}

func TestEnvToggleKeepsEditsMadeOutsideTheTUI(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	edited := strings.Replace(testMapping, "env = \"ALPHA_KEY\"\n", "env = \"ALPHA_KEY\"\nscope = \"none\"\n", 1)
	writeMapping(t, f.deps.MappingPath, edited)
	runKey(t, m, spaceKey)
	secret, _ := findSecret(t, f, "alpha")
	if secret.Scope != mapping.ScopeNone || secret.IsEnabled() {
		t.Fatalf("alpha = %+v; want scope none kept and enabled false", secret)
	}
}

func TestEnvColumnsAlignWithLongValues(t *testing.T) {
	f := newFixture(t)
	writeMapping(t, f.deps.MappingPath, testMapping+"\n[[secret]]\npass = \"terminator-app-specific-password\"\nenv = \"APPLE_APP_SPECIFIC_PASSWORD\"\n")
	lines := strings.Split(ansi.Strip(viewText(envModel(t, f))), "\n")
	header, row := "", ""
	for _, line := range lines {
		if strings.Contains(line, "ENTRY") {
			header = line
		}
		if strings.Contains(line, "terminator-app-specific-password") {
			row = line
		}
	}
	for _, column := range []struct{ title, value string }{{"ENV", "APPLE_APP"}, {"SCOPE", "global"}, {"SOURCE", "local"}} {
		got := ansi.StringWidth(row[:strings.Index(row, column.value)])
		if want := strings.Index(header, column.title); got != want {
			t.Errorf("%s starts at %d, header at %d:\n%s\n%s", column.value, got, want, header, row)
		}
	}
}

func TestEnvNewCreatesEntryAndLocalEnv(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = update(t, m, press("n"))
	m = typeKeys(t, m, "work/github")
	m = typeKeys(t, m, "github_token")
	if m.prompt != promptNewValue {
		t.Fatalf("prompt = %v, want promptNewValue", m.prompt)
	}
	m = typeKeys(t, m, "ghp-secret")
	if got := f.env.Show(t, "work/github"); got != "ghp-secret" {
		t.Fatalf("pass value = %q", got)
	}
	secret, ok := findSecret(t, f, "work/github")
	if !ok || secret.Env != "GITHUB_TOKEN" || secret.Ref != "" {
		t.Fatalf("secret = %+v, ok=%v; want local GITHUB_TOKEN", secret, ok)
	}
	if m.notice != "added work/github with env GITHUB_TOKEN" {
		t.Errorf("notice = %q", m.notice)
	}
}

func TestEnvNewRefusesExistingEntry(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = typeKeys(t, update(t, m, press("n")), "alpha")
	if m.prompt != promptNone || m.notice != "alpha exists; select it and press a" {
		t.Fatalf("prompt = %v, notice = %q", m.prompt, m.notice)
	}
	if got := f.env.Show(t, "alpha"); got != "alpha-value" {
		t.Fatalf("alpha value = %q, want unchanged", got)
	}
}

func TestEnvNewWithInvalidEnvCreatesNothing(t *testing.T) {
	f := newFixture(t)
	m := envModel(t, f)
	m = typeKeys(t, update(t, m, press("n")), "work/bad")
	m = typeKeys(t, typeKeys(t, m, "bad-name"), "value")
	if m.err == nil {
		t.Fatal("want an error for env bad-name")
	}
	if _, ok := findSecret(t, f, "work/bad"); ok {
		t.Fatal("mapping must not change")
	}
	if f.deps.Store.Exists("work/bad") {
		t.Fatal("pass entry must not be created")
	}
}

const alphaItem = `{"id":"a1","title":"Alpha","vault":{"name":"Private"},"fields":[` +
	`{"label":"credential","reference":"op://Private/Alpha/credential","type":"CONCEALED","value":"alpha-value"}]}`

const alphaRef = "op://Private/Alpha/credential"

// writeAlphaItem gives the fake op the item that `op item get Alpha` returns.
func writeAlphaItem(t *testing.T, f *fixture) {
	t.Helper()
	writeMapping(t, filepath.Join(f.env.Root, "op-item-Alpha.json"), alphaItem)
}

// pressEnvValue opens the value prompt on entry index and types value.
func openEnvValuePrompt(t *testing.T, m Model, downs int) Model {
	t.Helper()
	for range downs {
		m = update(t, m, press("j"))
	}
	m = update(t, m, press("e"))
	if m.prompt != promptEnvValue {
		t.Fatalf("prompt = %v, want promptEnvValue", m.prompt)
	}
	return m
}

func revealSelected(t *testing.T, m Model) Model {
	t.Helper()
	next, cmd := m.Update(press("enter"))
	if cmd == nil {
		t.Fatal("enter returned no command")
	}
	reveal, ok := revealFromBatch(t, cmd)
	if !ok {
		t.Fatal("enter did not return a reveal")
	}
	return update(t, next.(Model), reveal)
}

func TestEnvEnterRevealsSelectedValueAndEnterAgainHidesIt(t *testing.T) {
	f := newFixture(t)
	m := revealSelected(t, envModel(t, f))
	if m.reveal == nil || m.reveal.name != "alpha" || !strings.Contains(viewText(m), "alpha-value") {
		t.Fatalf("reveal = %+v; view:\n%s", m.reveal, viewText(m))
	}
	m = update(t, m, press("enter"))
	if m.reveal != nil || strings.Contains(viewText(m), "alpha-value") {
		t.Errorf("second enter must hide the value; reveal = %+v", m.reveal)
	}
}

func TestEnvMovingHidesRevealedValue(t *testing.T) {
	f := newFixture(t)
	m := revealSelected(t, envModel(t, f))
	m = update(t, m, press("j"))
	if m.reveal != nil {
		t.Error("moving the cursor must hide the value")
	}
}

func TestEnvValuePromptNamesWhereTheValueIsWritten(t *testing.T) {
	cases := map[string]struct {
		downs int
		want  string
	}{
		"1Password entry": {0, "New value for alpha (hidden)\nwrites 1Password " + alphaRef},
		"local entry":     {2, "New value for zeta (hidden)\nwrites pass"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			m := openEnvValuePrompt(t, envModel(t, newFixture(t)), tc.downs)
			m = update(t, m, press("s"))
			if got := m.promptView(); got != tc.want+"\n> •" {
				t.Errorf("prompt = %q, want %q", got, tc.want+"\n> •")
			}
		})
	}
}

func TestEnvEditLocalEntryWritesPassOnly(t *testing.T) {
	f := newFixture(t)
	m := openEnvValuePrompt(t, envModel(t, f), 2)
	m = typeKeys(t, m, "new-zeta")
	if got := f.env.Show(t, "zeta"); got != "new-zeta" {
		t.Errorf("pass zeta = %q, want new-zeta", got)
	}
	if m.notice != "set zeta in pass" {
		t.Errorf("notice = %q", m.notice)
	}
	for _, line := range f.env.Log(t, "op") {
		if strings.HasPrefix(line, "item edit") {
			t.Errorf("local entry ran %q", line)
		}
	}
}

func TestEnvEdit1PasswordEntryWritesOpThenPassThenMarksSynced(t *testing.T) {
	f := newFixture(t)
	writeAlphaItem(t, f)
	f.env.SetOp(t, alphaRef, "new-alpha")
	m := openEnvValuePrompt(t, envModel(t, f), 0)
	m = typeKeys(t, m, "new-alpha")
	edited, err := os.ReadFile(filepath.Join(f.env.Root, "op-item-edit-a1.json"))
	if err != nil || !strings.Contains(string(edited), "new-alpha") {
		t.Errorf("op edit input = %q, err = %v", edited, err)
	}
	if got := f.env.Show(t, "alpha"); got != "new-alpha" {
		t.Errorf("pass alpha = %q, want new-alpha", got)
	}
	if got := f.state.Entries["alpha"].SyncedAt; !got.Equal(f.now) {
		t.Errorf("SyncedAt = %v, want %v", got, f.now)
	}
	if m.notice != "set alpha in 1Password and pass" {
		t.Errorf("notice = %q", m.notice)
	}
	assertAlphaUnchanged(t, f)
}

// assertAlphaUnchanged runs a live check: after an edit, 1Password and pass
// must match, so the next sync has nothing to ask.
func assertAlphaUnchanged(t *testing.T, f *fixture) {
	t.Helper()
	current, err := f.deps.Mapping()
	if err != nil {
		t.Fatal(err)
	}
	s := syncer.Syncer{Source: f.deps.Source, Vault: f.deps.Store, State: &f.state, Now: f.deps.Now}
	entries, err := s.Check(context.Background(), current, []string{"alpha"})
	if err != nil || len(entries) != 1 || entries[0].Action != syncer.ActionUnchanged {
		t.Errorf("check = %+v, err = %v; want alpha unchanged", entries, err)
	}
}

func TestEnvEditWhenOpSignedOutLeavesPassAndSaysSo(t *testing.T) {
	f := newFixture(t)
	writeAlphaItem(t, f)
	f.env.SetOpSignedIn(t, false)
	m := openEnvValuePrompt(t, envModel(t, f), 0)
	m = typeKeys(t, m, "new-alpha")
	if m.err == nil || !strings.Contains(m.err.Error(), "1Password is signed out") {
		t.Errorf("err = %v, want a signed-out error", m.err)
	}
	if got := f.env.Show(t, "alpha"); got != "alpha-value" {
		t.Errorf("pass alpha = %q, want alpha-value", got)
	}
	for _, line := range f.env.Log(t, "op") {
		if strings.HasPrefix(line, "item edit") {
			t.Errorf("signed out ran %q", line)
		}
	}
}

func TestEnvEditHidesAValueRevealedBeforeIt(t *testing.T) {
	f := newFixture(t)
	m := revealSelected(t, envModel(t, f))
	m = update(t, m, press("e"))
	m = typeKeys(t, m, "new-alpha")
	if m.reveal != nil {
		t.Errorf("an edit must hide the old revealed value; reveal = %+v", m.reveal)
	}
}

func TestEnvEditIsRefusedWhileASyncRuns(t *testing.T) {
	m := envModel(t, newFixture(t))
	m.syncing = true
	m = update(t, m, press("e"))
	if m.prompt != promptNone || m.notice != "a sync is running; edit after it ends" {
		t.Errorf("prompt = %v, notice = %q", m.prompt, m.notice)
	}
}

func TestEnvViewSwitchHidesRevealedValue(t *testing.T) {
	m := revealSelected(t, envModel(t, newFixture(t)))
	m = update(t, m, press("tab"))
	if m.reveal != nil {
		t.Error("switching view must hide the value")
	}
}

func TestEnvEditWhenOpEditFailsKeepsPassValue(t *testing.T) {
	f := newFixture(t)
	writeAlphaItem(t, f)
	f.env.SetOpEditFails(t)
	m := openEnvValuePrompt(t, envModel(t, f), 0)
	m = typeKeys(t, m, "new-alpha")
	if m.err == nil {
		t.Error("a failed op edit must show an error")
	}
	if got := f.env.Show(t, "alpha"); got != "alpha-value" {
		t.Errorf("pass alpha = %q, want alpha-value", got)
	}
}

func TestEnvEditWhen1PasswordDoesNotKeepValueLeavesPassUnchanged(t *testing.T) {
	f := newFixture(t)
	writeAlphaItem(t, f)
	m := openEnvValuePrompt(t, envModel(t, f), 0)
	m = typeKeys(t, m, "new-alpha")
	want := "1Password did not keep the new value for alpha; pass unchanged"
	if m.err == nil || m.err.Error() != want {
		t.Errorf("err = %v, want %q", m.err, want)
	}
	if got := f.env.Show(t, "alpha"); got != "alpha-value" {
		t.Errorf("pass alpha = %q, want alpha-value", got)
	}
	if got := f.state.Entries["alpha"].SyncedAt; !got.IsZero() {
		t.Errorf("SyncedAt = %v, want zero", got)
	}
}

func TestEnvEditEmptyValueKeepsPromptOpen(t *testing.T) {
	f := newFixture(t)
	m := openEnvValuePrompt(t, envModel(t, f), 0)
	m = update(t, m, press("enter"))
	if m.prompt != promptEnvValue {
		t.Errorf("prompt = %v, want promptEnvValue", m.prompt)
	}
}

func TestEnvFooterListsShowAndEditKeys(t *testing.T) {
	footer := ansi.Strip(envModel(t, newFixture(t)).footer())
	if !strings.Contains(footer, "enter show/hide • e edit value • n new") {
		t.Errorf("footer = %q", footer)
	}
}
