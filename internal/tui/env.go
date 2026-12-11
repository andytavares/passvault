package tui

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/atavares-klaviyo/pass-vault/internal/mapping"
)

// updateEnv handles keys in the Env view.
func (m Model) updateEnv(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	name, secret := m.envSelection()
	switch msg.String() {
	case "up", "k", "down", "j":
		return m.moveEnvCursor(msg.String()), nil
	case "enter":
		return m.toggleRevealOf(name)
	case "e":
		return m.startEnvValue(name), nil
	case "n":
		m.prompt, m.input = promptNewName, ""
	case "a":
		if name != "" {
			m.prompt, m.input, m.pending = promptEnvName, secret.Env, name
		}
	case "space", "d":
		return m.toggleOrRemoveEnv(msg.String(), name, secret)
	case "A":
		if _, mapped := m.mapping.Find(name); mapped {
			return m, m.toggleAudit(name, secret.Audit)
		}
	}
	return m, nil
}

// moveEnvCursor moves the Env cursor and hides any revealed value.
func (m Model) moveEnvCursor(key string) Model {
	step := 1
	if key == "up" || key == "k" {
		step = -1
	}
	m.envCursor = clampIndex(m.envCursor+step, len(m.envEntries()))
	m.clearReveal()
	return m
}

// startEnvValue opens the hidden prompt for the entry's new value.
func (m Model) startEnvValue(name string) Model {
	if m.syncing {
		m.notice = "a sync is running; edit after it ends"
		return m
	}
	if name != "" {
		m.prompt, m.input, m.pending = promptEnvValue, "", name
	}
	return m
}

// submitEnvValue writes the typed value; an empty value keeps the prompt open.
func (m Model) submitEnvValue() (tea.Model, tea.Cmd) {
	if m.input == "" {
		return m, nil
	}
	name, value := m.pending, m.input
	m.prompt, m.input, m.pending = promptNone, "", ""
	m.clearReveal()
	return m, setValueCmd(m.deps, name, value)
}

// setValueCmd writes a local entry to pass. A 1Password entry goes to
// 1Password first, so pass never holds a value 1Password lacks.
func setValueCmd(deps Deps, name, value string) tea.Cmd {
	return func() tea.Msg {
		typed := []byte(value)
		defer clear(typed)
		current, err := deps.Mapping()
		if err != nil {
			return errMsg{err}
		}
		secret, _ := current.Find(name)
		if secret.Ref != "" {
			return setOnePasswordValue(deps, secret, typed)
		}
		if err := deps.Store.Insert(context.Background(), name, typed); err != nil {
			return errMsg{err}
		}
		return mutatedMsg{"set " + name + " in pass"}
	}
}

// setOnePasswordValue writes the secret's ref, reads it back, copies it to
// pass, then marks the entry synced.
func setOnePasswordValue(deps Deps, secret mapping.Secret, value []byte) tea.Msg {
	ctx, name, ref := context.Background(), secret.Pass, secret.Ref
	if !opHealthy(deps.Source) {
		return errMsg{fmt.Errorf("1Password is signed out; sign in and retry. %s is unchanged", name)}
	}
	if err := deps.Fields.SetField(ctx, ref, value); err != nil {
		return errMsg{err}
	}
	stored, err := deps.Source.Read(ctx, ref)
	if err != nil {
		return errMsg{err}
	}
	defer clear(stored)
	if !bytes.Equal(stored, value) {
		return errMsg{fmt.Errorf("1Password did not keep the new value for %s; pass unchanged", name)}
	}
	if err := deps.Store.Insert(ctx, name, value); err != nil {
		return errMsg{fmt.Errorf("%w; run a sync to copy it", err)}
	}
	if err := saveSynced(deps, name); err != nil {
		return errMsg{err}
	}
	return mutatedMsg{"set " + name + " in 1Password and pass"}
}

// saveSynced stamps the entry's sync time in the saved state.
func saveSynced(deps Deps, name string) error {
	state, err := deps.State()
	if err != nil {
		return err
	}
	state.MarkSynced(name, deps.Now())
	return deps.SaveState(state)
}

// toggleOrRemoveEnv turns the env variable on or off (space) or asks to
// remove it (d).
func (m Model) toggleOrRemoveEnv(key, name string, secret mapping.Secret) (tea.Model, tea.Cmd) {
	if name == "" {
		return m, nil
	}
	if secret.Env == "" {
		m.notice = "no env var on " + name + "; press a to add"
		return m, nil
	}
	if key == "d" {
		m.prompt, m.pending = promptEnvRemove, name
		return m, nil
	}
	return m, m.toggleEnv(name, secret.Env, secret.IsEnabled())
}

// envEntries lists every vault entry and every mapped pass, sorted, so a
// local entry whose pass file is missing can still be fixed here.
func (m Model) envEntries() []string {
	names := slices.Clone(m.vaultNames)
	for _, secret := range m.mapping.Secrets {
		if !slices.Contains(names, secret.Pass) {
			names = append(names, secret.Pass)
		}
	}
	slices.Sort(names)
	return names
}

// envSelection returns the entry name under the Env cursor and its secret.
func (m Model) envSelection() (string, mapping.Secret) {
	entries := m.envEntries()
	if m.envCursor >= len(entries) {
		return "", mapping.Secret{}
	}
	secret, _ := m.mapping.Find(entries[m.envCursor])
	return entries[m.envCursor], secret
}

// submitEnvNewName asks for the env name, unless the entry exists: the
// value prompt would overwrite it.
func (m Model) submitEnvNewName() (tea.Model, tea.Cmd) {
	name := strings.TrimSpace(m.input)
	if m.deps.Store.Exists(name) {
		m.prompt, m.input = promptNone, ""
		m.notice = name + " exists; select it and press a"
		return m, nil
	}
	return m.nextPrompt(promptNewEnv)
}

// submitNewEnv keeps the env name and asks for the entry's value.
func (m Model) submitNewEnv() (tea.Model, tea.Cmd) {
	env := strings.ToUpper(strings.TrimSpace(m.input))
	if env == "" {
		return m, nil
	}
	m.newEnv, m.input, m.prompt = env, "", promptNewValue
	return m, nil
}

// insertWithEnvCmd checks the env name, stores the value, then adds a local
// secret, so a bad name creates nothing.
func (m Model) insertWithEnvCmd(name, env, value string) tea.Cmd {
	deps := m.deps
	return func() tea.Msg {
		check := mapping.Mapping{Version: mapping.CurrentVersion, Secrets: []mapping.Secret{{Pass: name, Env: env}}}
		if err := check.Validate(); err != nil {
			return errMsg{err}
		}
		if msg, ok := insertCmd(deps.Store, name, value)().(errMsg); ok {
			return msg
		}
		if err := editSecret(deps, name, func(secret *mapping.Secret) { secret.Env = env }); err != nil {
			return errMsg{err}
		}
		return mutatedMsg{"added " + name + " with env " + env}
	}
}

// toggleEnv turns the env variable off, or back on by dropping the flag.
func (m Model) toggleEnv(name, env string, enabled bool) tea.Cmd {
	note := "env " + env + " on"
	if enabled {
		note = "env " + env + " off"
	}
	return m.editSecretCmd(name, note, func(secret *mapping.Secret) {
		if secret.IsEnabled() {
			off := false
			secret.Enabled = &off
		} else {
			secret.Enabled = nil
		}
	})
}

// toggleAudit turns the audit flag of the entry's secret on or off.
func (m Model) toggleAudit(name string, audited bool) tea.Cmd {
	note := "audit " + name + " on"
	if audited {
		note = "audit " + name + " off"
	}
	return m.editSecretCmd(name, note, func(secret *mapping.Secret) {
		secret.Audit = !secret.Audit
	})
}

// submitEnvName sets or renames the env variable of the prompt's entry.
func (m Model) submitEnvName() (tea.Model, tea.Cmd) {
	name, env := m.pending, strings.ToUpper(strings.TrimSpace(m.input))
	m.prompt, m.input, m.pending = promptNone, "", ""
	if env == "" {
		m.notice = "env unchanged"
		return m, nil
	}
	return m, m.editSecretCmd(name, "env "+env+" set on "+name, func(secret *mapping.Secret) {
		secret.Env = env
	})
}

// submitEnvRemove removes the env variable only when the typed name matches.
func (m Model) submitEnvRemove() (tea.Model, tea.Cmd) {
	name, typed := m.pending, strings.TrimSpace(m.input)
	m.prompt, m.input, m.pending = promptNone, "", ""
	secret, _ := m.mapping.Find(name)
	if typed != secret.Env {
		m.notice = "name did not match; env kept"
		return m, nil
	}
	return m, m.editSecretCmd(name, "env "+secret.Env+" removed", func(secret *mapping.Secret) {
		secret.Env, secret.Scope, secret.Commands, secret.Enabled = "", mapping.ScopeGlobal, nil, nil
	})
}

// editSecretCmd runs editSecret, then reports it so the model reloads.
func (m Model) editSecretCmd(pass, note string, change func(*mapping.Secret)) tea.Cmd {
	deps := m.deps
	return func() tea.Msg {
		if err := editSecret(deps, pass, change); err != nil {
			return errMsg{err}
		}
		return mutatedMsg{note}
	}
}

// editSecret applies change to the secret for pass as the file has it now,
// so edits made outside the TUI survive. It adds a local secret when none
// exists and removes a local one left without env.
func editSecret(deps Deps, pass string, change func(*mapping.Secret)) error {
	current, err := deps.Mapping()
	if err != nil {
		return err
	}
	secret, found := current.Find(pass)
	secret.Pass = pass
	change(&secret)
	switch {
	case !found:
		return mapping.AppendSecret(deps.MappingPath, secret)
	case secret.Env == "" && secret.Ref == "":
		return mapping.RemoveSecret(deps.MappingPath, pass)
	}
	return mapping.ReplaceSecret(deps.MappingPath, secret)
}

func (m Model) envPromptText() string {
	name := m.pending
	secret, _ := m.mapping.Find(name)
	switch m.prompt {
	case promptEnvName:
		return "Env name for " + name + "\n> " + m.input
	case promptEnvValue:
		target := "pass"
		if secret.Ref != "" {
			target = "1Password " + secret.Ref
		}
		return "New value for " + name + " (hidden)\nwrites " + target + "\n> " + mask(m.input)
	}
	return "Remove env " + secret.Env + " from " + name + " — type the env name to confirm\n> " + m.input
}

// envView renders one row per entry with its env variable settings.
func (m Model) envView() string {
	rows := [][]string{{" ", "ENTRY", "ENV", "SCOPE", "STATE", "AUDIT", "SOURCE"}}
	for i, name := range m.envEntries() {
		secret, ok := m.mapping.Find(name)
		rows = append(rows, []string{cursorMark(i == m.envCursor), name, envName(secret),
			envScope(secret), m.envState(secret), m.envAudit(secret), envSource(secret, ok)})
	}
	table := alignColumns(rows)
	table[0] = m.styles.dim.Render(table[0])
	title := m.styles.title.Render("Env vars") + m.styles.dim.Render(" ─ "+m.deps.MappingPath)
	lines := append([]string{title, ""}, table...)
	if name, _ := m.envSelection(); name != "" {
		lines = append(lines, "", "Value  "+m.valueText(name))
	}
	return strings.Join(lines, "\n")
}

// alignColumns pads each cell to its column's widest visible value.
func alignColumns(rows [][]string) []string {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for column, cell := range row {
			widths[column] = max(widths[column], lipgloss.Width(cell))
		}
	}
	lines := make([]string, len(rows))
	for i, row := range rows {
		cells := make([]string, len(row))
		for column, cell := range row {
			cells[column] = cell + strings.Repeat(" ", widths[column]-lipgloss.Width(cell))
		}
		lines[i] = strings.TrimRight(strings.Join(cells, " "), " ")
	}
	return lines
}

func envName(secret mapping.Secret) string {
	if secret.Env == "" {
		return "—"
	}
	return secret.Env
}

func envScope(secret mapping.Secret) string {
	switch {
	case secret.Env == "":
		return "—"
	case secret.Scope == mapping.ScopeCommand:
		return "command: " + strings.Join(secret.Commands, ",")
	case secret.Scope == mapping.ScopeNone:
		return "none"
	}
	return "global"
}

func (m Model) envState(secret mapping.Secret) string {
	switch {
	case secret.Env == "":
		return "—"
	case secret.IsEnabled():
		return m.styles.ok.Render("●") + " on"
	}
	return m.styles.warn.Render("○") + " off"
}

func (m Model) envAudit(secret mapping.Secret) string {
	if secret.Audit {
		return m.auditMark() + " on"
	}
	return "—"
}

func envSource(secret mapping.Secret, hasSecret bool) string {
	if hasSecret && secret.Ref != "" {
		return "1Password"
	}
	return "local"
}
