package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// registrationFixture 登记一份声明并断言事务成功，供各组复用。
func registrationFixture(t *testing.T, state *CatalogState, key, revision string,
	raw json.RawMessage) CatalogReceipt {
	t.Helper()
	receipt, err := RegisterComponentVersion(state, RegisterRequest{
		IdempotencyKey: key, ExpectedRegistryRevision: revision, Declaration: raw,
	}, declarationKeys())
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func TestRegisterTransaction(t *testing.T) {
	state := NewCatalogState()
	receipt := registrationFixture(t, &state, "key-1", state.Revision, json.RawMessage(declarationFixture))
	key := DeclarationKey{"knowledge_search", "1"}
	for _, tt := range []struct {
		name  string
		check func(*testing.T)
	}{
		{"created status and location", func(t *testing.T) {
			if receipt.Status != "201" ||
				receipt.Location != "/internal/v1/workflow-components/knowledge_search/versions/1" {
				t.Fatalf("receipt=%+v", receipt)
			}
		}},
		{"revision advanced once", func(t *testing.T) {
			if receipt.RegistryRevision != "2" || state.Revision != "2" || state.Sequence != 2 {
				t.Fatalf("revision=%s sequence=%d", state.Revision, state.Sequence)
			}
		}},
		{"pointer switched", func(t *testing.T) {
			version, err := CurrentVersion(state, "knowledge_search")
			if err != nil || version != "1" {
				t.Fatalf("version=%s err=%v", version, err)
			}
		}},
		{"description from independent column", func(t *testing.T) {
			text, err := PublishedDescription(state, key)
			declaration, err2 := PublishedDeclaration(state, key)
			if err != nil || err2 != nil || text != declaration.Description ||
				!strings.Contains(declaration.Digest, "sha256:") {
				t.Fatalf("text=%s err=%v %v", text, err, err2)
			}
		}},
		{"description not in digest", func(t *testing.T) {
			other := declarationWith(t, func(f map[string]json.RawMessage) {
				f["description"] = json.RawMessage(`"另一段用途说明。"`)
			})
			digest, err := ContractDigest(other)
			if err != nil || digest != receipt.ContractDigest {
				t.Fatalf("digest=%s err=%v", digest, err)
			}
		}},
	} {
		t.Run(tt.name, tt.check)
	}
}

func TestRegisterReplayAndConflicts(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(*testing.T, *CatalogState) error
		want error
	}{
		{"same key replay", func(t *testing.T, s *CatalogState) error {
			_, err := RegisterComponentVersion(s, RegisterRequest{
				IdempotencyKey: "key-1", ExpectedRegistryRevision: "1",
				Declaration: json.RawMessage(declarationFixture),
			}, declarationKeys())
			return err
		}, nil},
		{"same key different params", func(t *testing.T, s *CatalogState) error {
			_, err := RegisterComponentVersion(s, RegisterRequest{
				IdempotencyKey: "key-1", ExpectedRegistryRevision: "1",
				Declaration: declarationWith(t, func(f map[string]json.RawMessage) {
					f["description"] = json.RawMessage(`"改动用途说明。"`)
				}),
			}, declarationKeys())
			return err
		}, ErrReplay},
		{"version occupied", func(t *testing.T, s *CatalogState) error {
			_, err := RegisterComponentVersion(s, RegisterRequest{
				IdempotencyKey: "key-2", ExpectedRegistryRevision: s.Revision,
				Declaration: declarationWith(t, func(f map[string]json.RawMessage) {
					f["description"] = json.RawMessage(`"试图原地改写。"`)
				}),
			}, declarationKeys())
			return err
		}, ErrState},
		{"revision conflict", func(t *testing.T, s *CatalogState) error {
			_, err := RegisterComponentVersion(s, RegisterRequest{
				IdempotencyKey: "key-3", ExpectedRegistryRevision: "99",
				Declaration: declarationWith(t, func(f map[string]json.RawMessage) {
					f["type"] = json.RawMessage(`"model_call"`)
				}),
			}, declarationKeys())
			return err
		}, ErrState},
		{"bad syntax does not commit", func(t *testing.T, s *CatalogState) error {
			_, err := RegisterComponentVersion(s, RegisterRequest{
				IdempotencyKey: "key-4", ExpectedRegistryRevision: s.Revision,
				Declaration: declarationWith(t, func(f map[string]json.RawMessage) {
					delete(f, "rules")
				}),
			}, declarationKeys())
			return err
		}, ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state := NewCatalogState()
			first := registrationFixture(t, &state, "key-1", state.Revision,
				json.RawMessage(declarationFixture))
			before := state.Revision
			err := tt.run(t, &state)
			if !errors.Is(err, tt.want) || state.Revision != before || len(state.Versions) != 1 {
				t.Fatalf("err=%v revision=%s versions=%d", err, state.Revision, len(state.Versions))
			}
			if tt.want == nil {
				replay, err := RegisterComponentVersion(&state, RegisterRequest{
					IdempotencyKey: "key-1", ExpectedRegistryRevision: "1",
					Declaration: json.RawMessage(declarationFixture),
				}, declarationKeys())
				if err != nil || replay != first {
					t.Fatalf("replay=%+v err=%v", replay, err)
				}
			}
			description, err := PublishedDescription(state, DeclarationKey{"knowledge_search", "1"})
			if err != nil || description == "试图原地改写。" {
				t.Fatalf("published declaration rewritten: %s %v", description, err)
			}
		})
	}
}

func TestRegisterUpgradeAndMissing(t *testing.T) {
	state := NewCatalogState()
	registrationFixture(t, &state, "key-1", state.Revision, json.RawMessage(declarationFixture))
	upgrade := declarationWith(t, func(f map[string]json.RawMessage) {
		f["node_version"] = json.RawMessage(`"2"`)
	})
	second := registrationFixture(t, &state, "key-2", state.Revision, upgrade)
	for _, tt := range []struct {
		name    string
		key     DeclarationKey
		version string
		want    error
	}{
		{"original version", DeclarationKey{"knowledge_search", "1"}, "1", nil},
		{"upgraded version", DeclarationKey{"knowledge_search", "2"}, "2", nil},
		{"unknown version", DeclarationKey{"knowledge_search", "3"}, "", ErrNotFound},
		{"unknown type", DeclarationKey{"other", "1"}, "", ErrNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			declaration, err := PublishedDeclaration(state, tt.key)
			if !errors.Is(err, tt.want) || (err == nil && declaration.NodeVersion != tt.version) {
				t.Fatalf("version=%s err=%v", declaration.NodeVersion, err)
			}
		})
	}
	if second.RegistryRevision != "3" || state.Current["knowledge_search"] != "2" {
		t.Fatalf("upgrade not published: %+v %+v", second, state.Current)
	}
}
