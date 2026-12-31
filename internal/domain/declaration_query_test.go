package domain

import (
	"encoding/json"
	"errors"
	"testing"
)

// pageAuthorityFake 每页重新判权并逐项探测；撤权与不可用由注入参数模拟。
type pageAuthorityFake struct {
	authorizeErr error
	probeErr     error
	disabled     map[string]bool
	calls        int
}

func (f *pageAuthorityFake) Authorize(Scope, *CatalogCursor) error {
	f.calls++
	return f.authorizeErr
}

func (f *pageAuthorityFake) Probe(key DeclarationKey, digest string) (PageAvailability, error) {
	if f.probeErr != nil {
		return PageAvailability{}, f.probeErr
	}
	if digest == "" {
		return PageAvailability{}, ErrUnavailable
	}
	if f.disabled[key.Type] {
		return PageAvailability{availabilityDisabled, "环境检查未通过"}, nil
	}
	return PageAvailability{availabilityEnabled, ""}, nil
}

// availabilityAuthorityFake 只给权威可判定性结论，不参与本地规则推导。
type availabilityAuthorityFake struct{ err error }

func (f availabilityAuthorityFake) Confirm(AvailabilityQuery) error { return f.err }

// catalogWithTypes 按 type ASC 准备三份已发布版本，返回目录与当前修订。
func catalogWithTypes(t *testing.T) CatalogState {
	t.Helper()
	state := NewCatalogState()
	for i, name := range []string{"gamma_tool", "alpha_tool", "beta_tool"} {
		raw := declarationWith(t, func(f map[string]json.RawMessage) {
			f["type"] = json.RawMessage(`"` + name + `"`)
		})
		registrationFixture(t, &state, "key-"+string(rune('a'+i)), state.Revision, raw)
	}
	return state
}

func TestCatalogPaging(t *testing.T) {
	state := catalogWithTypes(t)
	for _, tt := range []struct {
		name      string
		req       ListComponentsRequest
		authority *pageAuthorityFake
		wantTypes []string
		wantNext  bool
		wantErr   error
	}{
		{"type ascending", ListComponentsRequest{Scope: Scope{"t", "e"}, Limit: 2},
			&pageAuthorityFake{}, []string{"alpha_tool", "beta_tool"}, true, nil},
		{"default limit", ListComponentsRequest{Scope: Scope{"t", "e"}},
			&pageAuthorityFake{}, []string{"alpha_tool", "beta_tool", "gamma_tool"}, false, nil},
		{"second page", ListComponentsRequest{Scope: Scope{"t", "e"}, Limit: 1,
			Cursor: &CatalogCursor{Revision: state.Revision, AfterType: "alpha_tool",
				Scope: Scope{"t", "e"}}},
			&pageAuthorityFake{}, []string{"beta_tool"}, true, nil},
		{"disabled still discoverable", ListComponentsRequest{Scope: Scope{"t", "e"}},
			&pageAuthorityFake{disabled: map[string]bool{"beta_tool": true}},
			[]string{"alpha_tool", "beta_tool", "gamma_tool"}, false, nil},
		{"revision drift", ListComponentsRequest{Scope: Scope{"t", "e"},
			Cursor: &CatalogCursor{Revision: "old", Scope: Scope{"t", "e"}}},
			&pageAuthorityFake{}, nil, false, ErrInput},
		{"scope drift", ListComponentsRequest{Scope: Scope{"t", "e"},
			Cursor: &CatalogCursor{Revision: state.Revision, Scope: Scope{"other", "e"}}},
			&pageAuthorityFake{}, nil, false, ErrInput},
		{"mode drift", ListComponentsRequest{Scope: Scope{"t", "e"}, Mode: "CHATFLOW",
			Cursor: &CatalogCursor{Revision: state.Revision, Scope: Scope{"t", "e"}}},
			&pageAuthorityFake{}, nil, false, ErrInput},
		{"over limit", ListComponentsRequest{Scope: Scope{"t", "e"}, Limit: 101},
			&pageAuthorityFake{}, nil, false, ErrInput},
		{"authorization unavailable", ListComponentsRequest{Scope: Scope{"t", "e"}},
			&pageAuthorityFake{authorizeErr: ErrAuthUnavailable}, nil, false, ErrAuthUnavailable},
		{"probe unavailable", ListComponentsRequest{Scope: Scope{"t", "e"}},
			&pageAuthorityFake{probeErr: ErrUnavailable}, nil, false, ErrUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			page, err := ListComponents(state, tt.req, tt.authority)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("want %v, got %v", tt.wantErr, err)
			}
			if tt.wantErr != nil || tt.authority.calls != 1 {
				return
			}
			if len(page.Items) != len(tt.wantTypes) || (page.NextCursor != nil) != tt.wantNext ||
				page.RegistryRevision != state.Revision {
				t.Fatalf("page=%+v", page)
			}
			for i, name := range tt.wantTypes {
				if page.Items[i].Type != name {
					t.Fatalf("order=%v", page.Items)
				}
			}
			if tt.name == "disabled still discoverable" {
				item := page.Items[1]
				if item.Availability != availabilityDisabled || item.Reason == "" {
					t.Fatalf("disabled item hidden: %+v", item)
				}
			}
		})
	}
}

func TestCatalogPagingAcrossPages(t *testing.T) {
	state := catalogWithTypes(t)
	authority := &pageAuthorityFake{}
	first, err := ListComponents(state, ListComponentsRequest{Scope: Scope{"t", "e"}, Limit: 1}, authority)
	if err != nil || first.NextCursor == nil {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	second, err := ListComponents(state, ListComponentsRequest{
		Scope: Scope{"t", "e"}, Limit: 1, Cursor: first.NextCursor,
	}, authority)
	if err != nil || len(second.Items) != 1 || second.Items[0].Type != "beta_tool" || authority.calls != 2 {
		t.Fatalf("second=%+v err=%v calls=%d", second, err, authority.calls)
	}
	drifted := *first.NextCursor
	drifted.Revision = "drift"
	_, err = ListComponents(state, ListComponentsRequest{
		Scope: Scope{"t", "e"}, Limit: 1, Cursor: &drifted,
	}, authority)
	if !errors.Is(err, ErrInput) || authority.calls != 2 {
		t.Fatalf("drift not rejected first: %v calls=%d", err, authority.calls)
	}
}

func TestEngineContractDigestRead(t *testing.T) {
	state := NewCatalogState()
	receipt := registrationFixture(t, &state, "key-1", state.Revision, json.RawMessage(declarationFixture))
	key := DeclarationKey{"knowledge_search", "1"}
	for _, tt := range []struct {
		name   string
		digest string
		engine bool
		want   error
	}{
		{"engine exact digest", receipt.ContractDigest, true, nil},
		{"bff optional digest", "", false, nil},
		{"bff matching digest", receipt.ContractDigest, false, nil},
		{"engine missing digest", "", true, ErrUnavailable},
		{"engine wrong digest", "sha256:other", true, ErrState},
		{"bff wrong digest", "sha256:other", false, ErrState},
		{"unknown version", receipt.ContractDigest, false, ErrNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lookup := key
			if tt.name == "unknown version" {
				lookup.NodeVersion = "9"
			}
			declaration, err := ReadComponentVersion(state, lookup, tt.digest, tt.engine)
			if !errors.Is(err, tt.want) || (err == nil && declaration.Digest != receipt.ContractDigest) {
				t.Fatalf("declaration=%+v err=%v", declaration, err)
			}
		})
	}
}

func TestAvailabilityChecks(t *testing.T) {
	parsed, err := ParseDeclaration(json.RawMessage(declarationFixture), declarationKeys())
	if err != nil {
		t.Fatal(err)
	}
	pass := ComponentChecks{
		Catalog: checkPass, Handler: checkPass, Environment: checkPass,
		Sandbox: checkNotApplicable, Authorization: checkPass,
	}
	query := func(checks ComponentChecks, declaration Declaration) AvailabilityQuery {
		return AvailabilityQuery{
			RegistryRevision: "rev-2", EngineRevision: "engine-1", Declaration: declaration,
			ContractDigest: declaration.Digest, Checks: checks,
		}
	}
	for _, tt := range []struct {
		name      string
		checks    ComponentChecks
		sandbox   bool
		authority AvailabilityAuthority
		want      error
		available string
		required  bool
	}{
		{"all pass", pass, false, availabilityAuthorityFake{}, nil, availabilityEnabled, false},
		{"handler fail", ComponentChecks{checkPass, checkFail, checkPass, checkNotApplicable, checkPass},
			false, availabilityAuthorityFake{}, nil, availabilityDisabled, false},
		{"authorization fail", ComponentChecks{checkPass, checkPass, checkPass, checkNotApplicable, checkFail},
			false, availabilityAuthorityFake{}, nil, availabilityDisabled, false},
		{"sandbox required pass", ComponentChecks{checkPass, checkPass, checkPass, checkPass, checkPass},
			true, availabilityAuthorityFake{}, nil, availabilityEnabled, true},
		{"sandbox required fail", ComponentChecks{checkPass, checkPass, checkPass, checkFail, checkPass},
			true, availabilityAuthorityFake{}, nil, availabilityDisabled, true},
		{"required but not applicable", pass, true, availabilityAuthorityFake{}, ErrUnavailable, "", false},
		{"not required but pass", ComponentChecks{checkPass, checkPass, checkPass, checkPass, checkPass},
			false, availabilityAuthorityFake{}, ErrUnavailable, "", false},
		{"catalog category mismatch", ComponentChecks{checkNotApplicable, checkPass, checkPass,
			checkNotApplicable, checkPass}, false, availabilityAuthorityFake{}, ErrUnavailable, "", false},
		{"authorization category mismatch", ComponentChecks{checkPass, checkPass, checkPass,
			checkNotApplicable, checkNotApplicable}, false, availabilityAuthorityFake{},
			ErrAuthUnavailable, "", false},
		{"authority unknown", pass, false, availabilityAuthorityFake{ErrAuthUnavailable},
			ErrAuthUnavailable, "", false},
		{"authority dependency unknown", pass, false, availabilityAuthorityFake{ErrUnavailable},
			ErrUnavailable, "", false},
		{"missing authority", pass, false, nil, ErrAuthUnavailable, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			declaration := parsed
			declaration.SandboxRequired = tt.sandbox
			result, err := CheckAvailability(query(tt.checks, declaration), tt.authority)
			if !errors.Is(err, tt.want) {
				t.Fatalf("want %v, got %v", tt.want, err)
			}
			if err != nil {
				return
			}
			if result.Availability != tt.available || result.SandboxRequired != tt.required {
				t.Fatalf("result=%+v", result)
			}
			if result.Availability == availabilityDisabled && result.Reason == "" {
				t.Fatal("disabled without reason")
			}
		})
	}
	bad := query(pass, parsed)
	bad.ContractDigest = "sha256:other"
	_, err = CheckAvailability(bad, availabilityAuthorityFake{})
	if !errors.Is(err, ErrState) {
		t.Fatalf("digest mismatch: %v", err)
	}
	_ = json.RawMessage(nil)
}
