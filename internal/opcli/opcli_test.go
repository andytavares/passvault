package opcli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atavares-klaviyo/pass-vault/internal/opcli"
	"github.com/atavares-klaviyo/pass-vault/internal/testenv"
)

func newClient(t *testing.T) (*testenv.Env, *opcli.Client) {
	t.Helper()
	env := testenv.New(t)
	return env, &opcli.Client{Runner: env.Runner()}
}

func TestReadReturnsFixtureBytes(t *testing.T) {
	env, client := newClient(t)
	env.SetOp(t, "op://Private/Item/field", "secret-bytes\n")
	got, err := client.Read(context.Background(), "op://Private/Item/field")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "secret-bytes\n" {
		t.Fatalf("Read = %q", got)
	}
}

func TestReadMissingRefMentionsRef(t *testing.T) {
	_, client := newClient(t)
	_, err := client.Read(context.Background(), "op://Private/Missing/field")
	if err == nil || !strings.Contains(err.Error(), "op://Private/Missing/field") {
		t.Fatalf("err = %v", err)
	}
}

func TestReadErrorHidesStdout(t *testing.T) {
	env, client := newClient(t)
	env.SetOp(t, "op://Private/Item/leak", "do-not-leak")
	// A failing read of a present fixture cannot happen with the fake op, so
	// assert the error path on a missing ref never carries another ref's value.
	_, err := client.Read(context.Background(), "op://Private/Missing/field")
	if err == nil || strings.Contains(err.Error(), "do-not-leak") {
		t.Fatalf("err = %v", err)
	}
}

func TestAccountFlagLogged(t *testing.T) {
	env, client := newClient(t)
	client.Account = "work"
	env.SetOp(t, "op://Private/Item/field", "v")
	if _, err := client.Read(context.Background(), "op://Private/Item/field"); err != nil {
		t.Fatal(err)
	}
	log := env.Log(t, "op")
	if len(log) != 1 || !strings.Contains(log[0], "--account work") {
		t.Fatalf("op log = %q", log)
	}
}

func TestSignedIn(t *testing.T) {
	env, client := newClient(t)
	env.SetOpSignedIn(t, true)
	if err := client.SignedIn(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// With app integration, `op whoami` fails until a command asks the app to
// authorize, so the check must run `op signin`.
func TestSignedInAsksTheAppToSignIn(t *testing.T) {
	env, client := newClient(t)
	env.SetOpSignedIn(t, true)
	if err := client.SignedIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	log := env.Log(t, "op")
	if len(log) != 1 || !strings.HasPrefix(log[0], "signin") {
		t.Fatalf("op log = %q", log)
	}
}

func TestSignedOutErrorHasHint(t *testing.T) {
	env, client := newClient(t)
	env.SetOpSignedIn(t, false)
	err := client.SignedIn(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Integrate with 1Password CLI") {
		t.Fatalf("err = %v", err)
	}
}

func TestListItems(t *testing.T) {
	env, client := newClient(t)
	env.SetOpItems(t, `[{"id":"a1","title":"PagerDuty","vault":{"name":"Private"}},{"id":"b2","title":"GitHub","vault":{"name":"Work"}}]`)
	items, err := client.ListItems(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "a1" || items[0].Title != "PagerDuty" || items[0].Vault != "Private" {
		t.Fatalf("items = %+v", items)
	}
}

func TestItemFieldsDecodesReferencesAndIgnoresValue(t *testing.T) {
	env, client := newClient(t)
	json := `{"id":"a1","title":"PagerDuty","vault":{"name":"Private"},"fields":[` +
		`{"label":"credential","reference":"op://Private/PagerDuty/credential","type":"CONCEALED","value":"super-secret"},` +
		`{"label":"notesPlain","reference":"op://Private/PagerDuty/notesPlain","type":"STRING"}]}`
	path := filepath.Join(env.Root, "op-item-a1.json")
	if err := os.WriteFile(path, []byte(json), 0o600); err != nil {
		t.Fatal(err)
	}
	item, err := client.ItemFields(context.Background(), "a1")
	if err != nil {
		t.Fatal(err)
	}
	if item.ID != "a1" || item.Vault != "Private" || len(item.Fields) != 2 {
		t.Fatalf("item = %+v", item)
	}
	field := item.Fields[0]
	if field.Label != "credential" || field.Reference != "op://Private/PagerDuty/credential" || field.Type != "CONCEALED" {
		t.Fatalf("field = %+v", field)
	}
}

const editableItem = `{"id":"a1","title":"App","vault":{"name":"Private"},"fields":[` +
	`{"label":"token","reference":"op://Private/App/token","type":"CONCEALED","value":"old-token"},` +
	`{"label":"user","reference":"op://Private/App/Login/user","type":"STRING","value":"keep-me"}]}`

func writeItem(t *testing.T, env *testenv.Env, document string) {
	t.Helper()
	path := filepath.Join(env.Root, "op-item-App.json")
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
}

func editedFields(t *testing.T, env *testenv.Env, id string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(env.Root, "op-item-edit-"+id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Fields []struct {
			Reference string `json:"reference"`
			Value     string `json:"value"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, field := range document.Fields {
		values[field.Reference] = field.Value
	}
	return values
}

func hasEditCall(env *testenv.Env, t *testing.T) bool {
	t.Helper()
	for _, line := range env.Log(t, "op") {
		if strings.HasPrefix(line, "item edit") {
			return true
		}
	}
	return false
}

func TestSetFieldWritesOnlyTheMatchingFieldAndKeepsValueOutOfArgv(t *testing.T) {
	env, client := newClient(t)
	writeItem(t, env, editableItem)
	if err := client.SetField(context.Background(), "op://Private/App/token", []byte(`new "quoted" token`)); err != nil {
		t.Fatal(err)
	}
	values := editedFields(t, env, "a1")
	if values["op://Private/App/token"] != `new "quoted" token` || values["op://Private/App/Login/user"] != "keep-me" {
		t.Fatalf("edited values = %v", values)
	}
	for _, line := range env.Log(t, "op") {
		if strings.Contains(line, "quoted") {
			t.Fatalf("value in argv: %q", line)
		}
	}
}

func TestSetFieldFindsFieldInSection(t *testing.T) {
	env, client := newClient(t)
	writeItem(t, env, editableItem)
	if err := client.SetField(context.Background(), "op://Private/App/Login/user", []byte("new-user")); err != nil {
		t.Fatal(err)
	}
	values := editedFields(t, env, "a1")
	if values["op://Private/App/Login/user"] != "new-user" || values["op://Private/App/token"] != "old-token" {
		t.Fatalf("edited values = %v", values)
	}
}

func TestSetFieldUsesVaultAndAccountInGetAndEdit(t *testing.T) {
	env, client := newClient(t)
	client.Account = "work"
	writeItem(t, env, editableItem)
	if err := client.SetField(context.Background(), "op://Private/App/token", []byte("v")); err != nil {
		t.Fatal(err)
	}
	log := env.Log(t, "op")
	want := []string{"item get App --vault Private --format json --account work", "item edit a1 --vault Private --account work"}
	if len(log) != 2 || log[0] != want[0] || log[1] != want[1] {
		t.Fatalf("op log = %q, want %q", log, want)
	}
}

func TestSetFieldUnknownFieldErrorsWithoutEdit(t *testing.T) {
	env, client := newClient(t)
	writeItem(t, env, editableItem)
	err := client.SetField(context.Background(), "op://Private/App/missing", []byte("v"))
	if err == nil || !strings.Contains(err.Error(), "op://Private/App/missing") {
		t.Fatalf("err = %v", err)
	}
	if hasEditCall(env, t) {
		t.Fatal("op item edit ran for an unknown field")
	}
}

func TestSetFieldShortRefErrorsWithoutRunningOp(t *testing.T) {
	env, client := newClient(t)
	err := client.SetField(context.Background(), "op://Private/App", []byte("v"))
	if err == nil || !strings.Contains(err.Error(), "op://Private/App") {
		t.Fatalf("err = %v", err)
	}
	if len(env.Log(t, "op")) != 0 {
		t.Fatalf("op ran for a malformed ref: %q", env.Log(t, "op"))
	}
}

func TestSetFieldRefusesItemWithPasskey(t *testing.T) {
	env, client := newClient(t)
	writeItem(t, env, strings.Replace(editableItem, `"fields":[`, `"fields":[{"label":"x","reference":"op://Private/App/x","type":"PassKey"},`, 1))
	err := client.SetField(context.Background(), "op://Private/App/token", []byte("v"))
	if err == nil || !strings.Contains(err.Error(), "passkey") {
		t.Fatalf("err = %v", err)
	}
	if hasEditCall(env, t) {
		t.Fatal("op item edit ran for an item with a passkey")
	}
}

func TestSetFieldEditFailureReturnsStderrNotValue(t *testing.T) {
	env, client := newClient(t)
	writeItem(t, env, editableItem)
	env.SetOpEditFails(t)
	err := client.SetField(context.Background(), "op://Private/App/token", []byte("brand-new-secret"))
	if err == nil || !strings.Contains(err.Error(), "edit failed") || strings.Contains(err.Error(), "brand-new-secret") {
		t.Fatalf("err = %v", err)
	}
}

func TestSetFieldRejectsInvalidUTF8WithoutRunningOp(t *testing.T) {
	env, client := newClient(t)
	writeItem(t, env, editableItem)
	err := client.SetField(context.Background(), "op://Private/App/token", []byte{'a', 0xc3})
	if err == nil || !strings.Contains(err.Error(), "not valid UTF-8") {
		t.Fatalf("err = %v, want a UTF-8 error", err)
	}
	if lines := env.Log(t, "op"); len(lines) != 0 {
		t.Fatalf("op ran: %v", lines)
	}
}

func TestSetFieldAllowsTheWordPasskeyInsideAValue(t *testing.T) {
	env, client := newClient(t)
	writeItem(t, env, strings.Replace(editableItem, `"keep-me"`, `"mypasskey1"`, 1))
	if err := client.SetField(context.Background(), "op://Private/App/token", []byte("new-token")); err != nil {
		t.Fatalf("err = %v; a value that only contains the word must not block the edit", err)
	}
}
