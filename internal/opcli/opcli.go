// Package opcli wraps the 1Password CLI (op). Secrets pass only through
// stdin and stdout. Only SetField touches item field values, as raw bytes.
package opcli

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/atavares-klaviyo/pass-vault/internal/execx"
)

// passkeyPattern finds "passkey" as a whole JSON string, such as a field
// type, so a value that only contains the word does not match.
var passkeyPattern = regexp.MustCompile(`(?i)"passkey"`)

// Client talks to op for one optional account.
type Client struct {
	Runner  execx.Runner
	Account string
}

// Item is one 1Password item, without any field values.
type Item struct {
	ID     string
	Title  string
	Vault  string
	Fields []Field
}

// Field is one field of an Item. Value is deliberately absent.
type Field struct {
	Label     string
	Reference string
	Type      string
}

// opCmd builds an op command, adding --account when set.
func (c *Client) opCmd(args ...string) execx.Cmd {
	if c.Account != "" {
		args = append(args, "--account", c.Account)
	}
	return execx.Cmd{Name: "op", Args: args}
}

// Read returns the secret at ref (op://Vault/Item/field).
func (c *Client) Read(ctx context.Context, ref string) ([]byte, error) {
	result, err := c.Runner.Run(ctx, c.opCmd("read", "-n", ref))
	if err != nil {
		// op errors can echo argv; stderr names the ref, stdout may hold a
		// partial secret, so only stderr goes into the error.
		return nil, fmt.Errorf("op read %s: %s", ref, strings.TrimSpace(string(result.Stderr)))
	}
	return result.Stdout, nil
}

// SignedIn reports whether op can reach a 1Password account.
func (c *Client) SignedIn(ctx context.Context) error {
	if _, err := c.Runner.Run(ctx, c.opCmd("signin")); err != nil {
		return fmt.Errorf("op signin: %w\nOpen 1Password > Settings > Developer > Integrate with 1Password CLI, then retry", err)
	}
	return nil
}

type listEntry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Vault struct {
		Name string `json:"name"`
	} `json:"vault"`
}

// ListItems returns every item op can see, without field values.
func (c *Client) ListItems(ctx context.Context) ([]Item, error) {
	result, err := c.Runner.Run(ctx, c.opCmd("item", "list", "--format", "json"))
	if err != nil {
		return nil, err
	}
	var entries []listEntry
	if err := json.Unmarshal(result.Stdout, &entries); err != nil {
		return nil, fmt.Errorf("op item list: %w", err)
	}
	items := make([]Item, len(entries))
	for i, entry := range entries {
		items[i] = Item{ID: entry.ID, Title: entry.Title, Vault: entry.Vault.Name}
	}
	return items, nil
}

type itemDocument struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Vault struct {
		Name string `json:"name"`
	} `json:"vault"`
	Fields []struct {
		Label     string `json:"label"`
		Reference string `json:"reference"`
		Type      string `json:"type"`
	} `json:"fields"`
}

// ItemFields returns item id with its field labels, references and types.
// The JSON's field values are never decoded.
func (c *Client) ItemFields(ctx context.Context, id string) (Item, error) {
	result, err := c.Runner.Run(ctx, c.opCmd("item", "get", id, "--format", "json"))
	if err != nil {
		return Item{}, err
	}
	var document itemDocument
	if err := json.Unmarshal(result.Stdout, &document); err != nil {
		return Item{}, fmt.Errorf("op item get %s: %w", id, err)
	}
	item := Item{ID: document.ID, Title: document.Title, Vault: document.Vault.Name}
	for _, field := range document.Fields {
		item.Fields = append(item.Fields, Field{Label: field.Label, Reference: field.Reference, Type: field.Type})
	}
	return item, nil
}

// SetField replaces the value of the field at ref (op://VAULT/ITEM/[SECTION/]FIELD).
// It edits through the item's JSON on stdin, so the value never reaches argv.
func (c *Client) SetField(ctx context.Context, ref string, value []byte) error {
	if !utf8.Valid(value) {
		return fmt.Errorf("new value for %s is not valid UTF-8", ref)
	}
	vault, item, err := splitRef(ref)
	if err != nil {
		return err
	}
	got, err := c.Runner.Run(ctx, c.opCmd("item", "get", item, "--vault", vault, "--format", "json"))
	defer clear(got.Stdout)
	if err != nil {
		return fmt.Errorf("op item get %s: %s", ref, strings.TrimSpace(string(got.Stderr)))
	}
	if passkeyPattern.Match(got.Stdout) {
		return fmt.Errorf("op item %s may hold a passkey that a JSON edit would overwrite; edit it in 1Password", ref)
	}
	id, edited, err := withFieldValue(got.Stdout, ref, value)
	defer clear(edited)
	if err != nil {
		return err
	}
	edit := c.opCmd("item", "edit", id, "--vault", vault)
	edit.Stdin = edited
	done, err := c.Runner.Run(ctx, edit)
	if err != nil {
		return fmt.Errorf("op item edit %s: %s", ref, strings.TrimSpace(string(done.Stderr)))
	}
	return nil
}

// splitRef returns the vault and item of op://VAULT/ITEM/[SECTION/]FIELD.
func splitRef(ref string) (vault, item string, err error) {
	parts := strings.Split(strings.TrimPrefix(ref, "op://"), "/")
	if !strings.HasPrefix(ref, "op://") || len(parts) < 3 {
		return "", "", fmt.Errorf("op reference %s needs op://VAULT/ITEM/FIELD", ref)
	}
	return parts[0], parts[1], nil
}

// withFieldValue returns the item's id and its JSON with the field at ref set
// to value. Other fields stay raw bytes. The caller clears the returned JSON.
func withFieldValue(itemJSON []byte, ref string, value []byte) (string, []byte, error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(itemJSON, &document); err != nil {
		return "", nil, fmt.Errorf("op item get %s: %w", ref, err)
	}
	defer clearRaw(document)
	var fields []map[string]json.RawMessage
	if err := json.Unmarshal(document["fields"], &fields); err != nil {
		return "", nil, fmt.Errorf("op item get %s: %w", ref, err)
	}
	defer func() {
		for _, field := range fields {
			clearRaw(field)
		}
	}()
	encoded, _ := json.Marshal(string(value))
	defer clear(encoded)
	for _, field := range fields {
		if fieldReference(field) == ref {
			field["value"] = encoded
			return marshalItem(document, fields, ref)
		}
	}
	return "", nil, fmt.Errorf("op item has no field %s", ref)
}

func fieldReference(field map[string]json.RawMessage) string {
	var reference string
	_ = json.Unmarshal(field["reference"], &reference)
	return reference
}

func marshalItem(document map[string]json.RawMessage, fields []map[string]json.RawMessage, ref string) (string, []byte, error) {
	rawFields, err := json.Marshal(fields)
	if err != nil {
		return "", nil, err
	}
	defer clear(rawFields)
	var id string
	if err := json.Unmarshal(document["id"], &id); err != nil {
		return "", nil, fmt.Errorf("op item get %s: %w", ref, err)
	}
	document["fields"] = rawFields
	edited, err := json.Marshal(document)
	return id, edited, err
}

func clearRaw(raw map[string]json.RawMessage) {
	for _, value := range raw {
		clear(value)
	}
}
