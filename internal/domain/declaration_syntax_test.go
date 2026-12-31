package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// 声明语法与登记、目录、实例、能力各组的共用假权威；不发起网络或数据库调用。
type declarationKeysFake struct {
	executors map[string]bool
	rules     map[string]bool
	kinds     map[string]bool
	sandbox   map[string]bool
}

func (f declarationKeysFake) Executor(key string) bool        { return f.executors[key] }
func (f declarationKeysFake) Rule(key string) bool            { return f.rules[key] }
func (f declarationKeysFake) ResourceKind(key string) bool    { return f.kinds[key] }
func (f declarationKeysFake) SandboxExecutor(key string) bool { return f.sandbox[key] }

func declarationKeys() declarationKeysFake {
	return declarationKeysFake{
		executors: map[string]bool{"knowledge_search": true, "code": true, "assign": true, "end": true},
		rules: map[string]bool{
			"knowledge_citation_integrity": true, "outputs_binding": true, "subgraph_container": true,
			"top_level_timeout": true, "error_policy": true, "object_expression": true,
			"loop_container": true, "dynamic_outlets": true,
		},
		kinds:   map[string]bool{"KNOWLEDGE_BASE": true, "MODEL": true},
		sandbox: map[string]bool{"code": true},
	}
}

// declarationFixture 是声明语法 V1 的 14 键完整样本，非现有运行目录。
const declarationFixture = `{
 "definition_version": 1, "type": "knowledge_search", "node_version": "1",
 "title": "知识检索", "category": "knowledge", "description": "按授权版本检索。",
 "behavior": {"executor": "knowledge_search", "effect": "READ", "failure": "FAIL_NODE"},
 "ports": {"in": [{"key": "", "min_edges": 1, "max_edges": null}],
           "out": [{"key": "", "min_edges": 1, "max_edges": null}]},
 "config_schema": {"$schema": "https://json-schema.org/draft/2020-12/schema",
   "type": "object", "additionalProperties": false,
   "properties": {"limit": {"type": "integer"}}},
 "input_schema": {"type": "object", "additionalProperties": false,
   "required": ["query"], "properties": {"query": {"type": "string"}}},
 "output_schema": {"$defs": {"item": {"type": "object", "additionalProperties": false}},
   "type": "object", "additionalProperties": false,
   "properties": {"item": {"$ref": "#/$defs/item"}}},
 "bindings": [{"path": "/config/knowledge_refs/*", "kinds": ["KNOWLEDGE_BASE"],
   "many": true, "action_required": false}],
 "ui": [{"path": "/inputs/query", "label": "检索问题", "widget": "variable"}],
 "rules": ["knowledge_citation_integrity"]}`

// declarationWith 只改顶层键后重新编码，用于表驱动反例注入。
func declarationWith(t *testing.T, mutate func(map[string]json.RawMessage)) json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(declarationFixture), &fields); err != nil {
		t.Fatal(err)
	}
	mutate(fields)
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// setRaw 缩短表驱动反例的注入行，避免长字符串挤占显示列。
func setRaw(f map[string]json.RawMessage, key, value string) {
	f[key] = json.RawMessage(value)
}

// syntaxCase 是声明语法的一组输入反例与期望哨兵。
type syntaxCase struct {
	name   string
	mutate func(map[string]json.RawMessage)
	want   error
}

func syntaxStructureCases() []syntaxCase {
	return []syntaxCase{
		{"valid 14 keys", func(map[string]json.RawMessage) {}, nil},
		{"unknown top key", func(f map[string]json.RawMessage) {
			setRaw(f, "registry_revision", `"1"`)
		}, ErrInput},
		{"missing top key", func(f map[string]json.RawMessage) { delete(f, "rules") }, ErrInput},
		{"unknown definition version", func(f map[string]json.RawMessage) {
			setRaw(f, "definition_version", `2`)
		}, ErrInput},
		{"unknown node version", func(f map[string]json.RawMessage) {
			setRaw(f, "node_version", `"01"`)
		}, ErrInput},
		{"bad type key", func(f map[string]json.RawMessage) { setRaw(f, "type", `"Bad_Type"`) }, ErrInput},
		{"bad category", func(f map[string]json.RawMessage) { setRaw(f, "category", `"other"`) }, ErrInput},
		{"empty description", func(f map[string]json.RawMessage) { setRaw(f, "description", `""`) }, ErrInput},
		{"long description", func(f map[string]json.RawMessage) {
			setRaw(f, "description", `"`+strings.Repeat("用", 501)+`"`)
		}, ErrInput},
		{"unknown executor", func(f map[string]json.RawMessage) {
			setRaw(f, "behavior", `{"executor":"http://evil","effect":"READ","failure":"FAIL_NODE"}`)
		}, ErrInput},
		{"unknown effect", func(f map[string]json.RawMessage) {
			setRaw(f, "behavior", `{"executor":"knowledge_search","effect":"ALL","failure":"FAIL_NODE"}`)
		}, ErrInput},
		{"unknown failure", func(f map[string]json.RawMessage) {
			setRaw(f, "behavior", `{"executor":"knowledge_search","effect":"READ","failure":"IGNORE"}`)
		}, ErrInput},
	}
}

func syntaxAuthorityCases() []syntaxCase {
	return []syntaxCase{
		{"unknown rule", func(f map[string]json.RawMessage) { setRaw(f, "rules", `["evil_rule"]`) }, ErrInput},
		{"duplicate rule", func(f map[string]json.RawMessage) {
			setRaw(f, "rules", `["outputs_binding","outputs_binding"]`)
		}, ErrInput},
		{"unknown binding kind", func(f map[string]json.RawMessage) {
			setRaw(f, "bindings", `[{"path":"/config/refs/*","kinds":["SECRET"],`+
				`"many":true,"action_required":false}]`)
		}, ErrInput},
		{"unknown widget", func(f map[string]json.RawMessage) {
			setRaw(f, "ui", `[{"path":"/inputs/query","label":"q","widget":"script"}]`)
		}, ErrInput},
		{"duplicate ports", func(f map[string]json.RawMessage) {
			setRaw(f, "ports", `{"in":[],"out":[{"key":"","min_edges":0,"max_edges":null},`+
				`{"key":"","min_edges":0,"max_edges":null}]}`)
		}, ErrInput},
		{"bad port bounds", func(f map[string]json.RawMessage) {
			setRaw(f, "ports", `{"in":[],"out":[{"key":"","min_edges":3,"max_edges":2}]}`)
		}, ErrInput},
	}
}

func syntaxSchemaCases() []syntaxCase {
	const closed = `"type":"object","additionalProperties":false`
	return []syntaxCase{
		{"external ref", func(f map[string]json.RawMessage) {
			setRaw(f, "output_schema", `{`+closed+`,"properties":{"item":`+
				`{"$ref":"https://example.invalid/item.json"}}}`)
		}, ErrInput},
		{"relative ref", func(f map[string]json.RawMessage) {
			setRaw(f, "output_schema", `{`+closed+`,"properties":{"item":`+
				`{"$ref":"other.json#/$defs/item"}}}`)
		}, ErrInput},
		{"unresolvable local ref", func(f map[string]json.RawMessage) {
			setRaw(f, "output_schema", `{`+closed+`,"properties":{"item":{"$ref":"#/$defs/missing"}}}`)
		}, ErrInput},
		{"external identity", func(f map[string]json.RawMessage) {
			setRaw(f, "output_schema", `{"$id":"https://example.invalid/x",`+closed+`}`)
		}, ErrInput},
		{"schema not object", func(f map[string]json.RawMessage) {
			setRaw(f, "input_schema", `{"type":"array","additionalProperties":false}`)
		}, ErrInput},
		{"schema wrong draft", func(f map[string]json.RawMessage) {
			setRaw(f, "input_schema",
				`{"$schema":"https://json-schema.org/draft/2019-09/schema",`+closed+`}`)
		}, ErrInput},
		{"open schema without dictionary", func(f map[string]json.RawMessage) {
			setRaw(f, "input_schema", `{"type":"object"}`)
		}, ErrInput},
	}
}

// runSyntaxCases 是各组反例的公共表驱动执行入口。
func runSyntaxCases(t *testing.T, cases []syntaxCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseDeclaration(declarationWith(t, tt.mutate), declarationKeys())
			if (err == nil) != (tt.want == nil) || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("want %v, got %v", tt.want, err)
			}
		})
	}
}

func TestDeclarationSyntax(t *testing.T)        { runSyntaxCases(t, syntaxStructureCases()) }
func TestDeclarationAuthorityKeys(t *testing.T) { runSyntaxCases(t, syntaxAuthorityCases()) }
func TestDeclarationSchemaSyntax(t *testing.T)  { runSyntaxCases(t, syntaxSchemaCases()) }

func TestDeclarationAuthorityAndDigest(t *testing.T) {
	for _, tt := range []struct {
		name      string
		authority DeclarationAuthority
		want      error
	}{
		{"injected authority", declarationKeys(), nil},
		{"missing authority", nil, ErrUnavailable},
		{"empty authority", declarationKeysFake{}, ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseDeclaration(json.RawMessage(declarationFixture), tt.authority)
			if tt.want == nil && err != nil || tt.want != nil && !errors.Is(err, tt.want) {
				t.Fatalf("want %v, got %v", tt.want, err)
			}
		})
	}
	base, err := ParseDeclaration(json.RawMessage(declarationFixture), declarationKeys())
	if err != nil {
		t.Fatal(err)
	}
	if base.Type != "knowledge_search" || base.SandboxRequired {
		t.Fatalf("unexpected projection: %+v", base)
	}
	for _, tt := range []struct {
		name    string
		mutate  func(map[string]json.RawMessage)
		same    bool
		sandbox bool
	}{
		{"description only", func(f map[string]json.RawMessage) {
			f["description"] = json.RawMessage(`"另一段用途说明。"`)
		}, true, false},
		{"config schema changed", func(f map[string]json.RawMessage) {
			f["config_schema"] = json.RawMessage(`{"type":"object","additionalProperties":false,` +
				`"properties":{"limit":{"type":"number"}}}`)
		}, false, false},
		{"code executor", func(f map[string]json.RawMessage) {
			f["behavior"] = json.RawMessage(`{"executor":"code","effect":"NONE","failure":"FAIL_NODE"}`)
		}, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := declarationWith(t, tt.mutate)
			digest, err := ContractDigest(raw)
			if err != nil || (digest == base.Digest) != tt.same {
				t.Fatalf("digest=%s err=%v", digest, err)
			}
			parsed, err := ParseDeclaration(raw, declarationKeys())
			if err != nil || parsed.SandboxRequired != tt.sandbox {
				t.Fatalf("sandbox=%v err=%v", parsed.SandboxRequired, err)
			}
		})
	}
}

func TestVersionContextAndDescription(t *testing.T) {
	for _, tt := range []struct {
		name    string
		context VersionContext
		want    error
	}{
		{"four independent versions", VersionContext{"1", "2", "1.1", "rev-7"}, nil},
		{"legacy schema version", VersionContext{"1", "1", "1.0", "rev-7"}, nil},
		{"wrong declaration syntax", VersionContext{"2", "1", "1.1", "rev-7"}, ErrInput},
		{"unknown schema version", VersionContext{"1", "1", "1.2", "rev-7"}, ErrInput},
		{"derived node version", VersionContext{"1", "1.1", "1.1", "rev-7"}, ErrInput},
		{"empty registry revision", VersionContext{"1", "1", "1.1", ""}, ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckVersionContext(tt.context); !errors.Is(err, tt.want) {
				t.Fatalf("want %v, got %v", tt.want, err)
			}
		})
	}
	for _, tt := range []struct {
		name string
		text string
		want error
	}{
		{"one char", "用", nil},
		{"trimmed text", "  说明用途。  ", nil},
		{"limit", strings.Repeat("用", 500), nil},
		{"empty", "   ", ErrInput},
		{"over limit", strings.Repeat("用", 501), ErrInput},
		{"control char", "说明\n换行", ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateDescription(tt.text); !errors.Is(err, tt.want) {
				t.Fatalf("want %v, got %v", tt.want, err)
			}
		})
	}
}
