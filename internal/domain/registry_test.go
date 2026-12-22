package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// fixtureRegistry 是 Engine §2.8 当前响应的固定线规样本；不是本地授权来源。
func fixtureRegistry() Registry {
	const closed = `"type":"object","additionalProperties":false`
	const outputs = `{` + closed + `,"properties":{"outputs":{"type":"object"}}}`
	const condition = `{` + closed + `,"required":["inputs"],"properties":{"inputs":{` + closed +
		`,"properties":{"condition":{"type":"object"}},"required":["condition"]}}}`
	const mcp = `{` + closed + `,"required":["resource_ref"],"properties":{"resource_ref":{"type":"object"},` +
		`"inputs":{"type":"object"},"timeout_ms":{"type":"integer","minimum":0,"maximum":30000}}}`
	inout, empty := []string{""}, []string{}
	return Registry{RegistryRevision, []Capability{
		{"start", "1", json.RawMessage(`{` + closed + `}`), empty, inout, empty, "AVAILABLE"},
		{"end", "1", json.RawMessage(outputs), inout, empty, empty, "AVAILABLE"},
		{"assign", "1", json.RawMessage(outputs), inout, inout, empty, "AVAILABLE"},
		{"if_else", "1", json.RawMessage(condition), inout, []string{"true", "false"}, empty, "AVAILABLE"},
		{"mcp_tool", "1", json.RawMessage(mcp), inout, inout, []string{"MCP"}, "DISABLED"},
	}}
}

const basicDSL = `{"schema_version":"1.0","workflow_id":"workflow","inputs":{"a":{"type":"integer","required":true}},` +
	`"outputs":{"b":{"type":"number","required":true}},"policy":{},"nodes":[` +
	`{"id":"s","type":"start","node_version":"1"},` +
	`{"id":"a","type":"assign","node_version":"1","outputs":{"n":{"var":["s","a"]}}},` +
	`{"id":"e","type":"end","node_version":"1","outputs":{"b":{"var":["a","n"]}}}],` +
	`"edges":[{"source":"s","target":"a"},{"source":"a","target":"e"}]}`

func graphFrom(t *testing.T, raw string) Graph {
	t.Helper()
	var g Graph
	if err := Decode([]byte(raw), &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestRegistryGraph(t *testing.T) {
	for _, tt := range []struct {
		name, raw string
		valid     bool
	}{
		{"linear typed output", basicDSL, true},
		{"unknown node version", strings.Replace(basicDSL, `"type":"assign","node_version":"1"`,
			`"type":"assign","node_version":"2"`, 1), false},
		{"unsupported config", strings.Replace(basicDSL, `"type":"assign"`,
			`"type":"assign","config":{}`, 1), false},
		{"unsupported policy", strings.Replace(basicDSL, `"policy":{}`, `"policy":{"debug":true}`, 1), false},
		{"port mismatch", strings.Replace(basicDSL, `"target":"a"`,
			`"target":"a","target_port":"default"`, 1), false},
		{"duplicate edge", strings.Replace(basicDSL, `{"source":"s","target":"a"}`,
			`{"source":"s","target":"a"},{"source":"s","target":"a"}`, 1), false},
		{"forward reference", strings.Replace(basicDSL, `["s","a"]`, `["e","b"]`, 1), false},
		{"optional input", strings.Replace(basicDSL, `"required":true`, `"required":false`, 1), false},
		{"type mismatch", strings.Replace(basicDSL, `"type":"number"`, `"type":"string"`, 1), false},
		{"nullable mismatch", strings.Replace(basicDSL, `"type":"integer","required":true`,
			`"type":"integer","required":true,"nullable":true`, 1), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			issues, err := CheckRegistry(graphFrom(t, tt.raw), fixtureRegistry())
			if err != nil || (len(issues) == 0) != tt.valid {
				t.Fatalf("issues=%v error=%v", issues, err)
			}
		})
	}
}

const branchDSL = `{"schema_version":"1.0","workflow_id":"workflow","inputs":{},` +
	`"outputs":{"b":{"type":"boolean","required":true}},"policy":{},"nodes":[` +
	`{"id":"s","type":"start","node_version":"1"},` +
	`{"id":"c","type":"if_else","node_version":"1","inputs":{"condition":{"literal":true}}},` +
	`{"id":"a","type":"assign","node_version":"1","outputs":{"n":{"literal":true}}},` +
	`{"id":"e","type":"end","node_version":"1","outputs":{"b":{"literal":true}}}],` +
	`"edges":[{"source":"s","target":"c"},{"source":"c","target":"a","source_port":"true"},` +
	`{"source":"c","target":"e","source_port":"false"},{"source":"a","target":"e"}]}`

func TestRegistryBranch(t *testing.T) {
	for _, tt := range []struct {
		name, raw string
		valid     bool
	}{
		{"both branches", branchDSL, true},
		{"branch-only reference", strings.Replace(branchDSL, `"b":{"literal":true}`,
			`"b":{"var":["a","n"]}`, 1), false},
		{"condition type", strings.Replace(branchDSL, `"condition":{"literal":true}`,
			`"condition":{"literal":1}`, 1), false},
		{"missing branch", strings.Replace(branchDSL, `"source_port":"false"`,
			`"source_port":"true"`, 1), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			issues, err := CheckRegistry(graphFrom(t, tt.raw), fixtureRegistry())
			if err != nil || (len(issues) == 0) != tt.valid {
				t.Fatalf("issues=%v error=%v", issues, err)
			}
		})
	}
}

func TestRegistryDrift(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*Registry)
	}{
		{"new revision", func(r *Registry) { r.Revision = "future" }},
		{"schema drift", func(r *Registry) { r.Items[0].Config = json.RawMessage(`{}`) }},
		{"port drift", func(r *Registry) { r.Items[0].Outputs = []string{"default"} }},
		{"duplicate", func(r *Registry) { r.Items = append(r.Items, r.Items[0]) }},
		{"unknown status", func(r *Registry) { r.Items[0].Availability = "MAYBE" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := fixtureRegistry()
			tt.change(&r)
			_, err := CheckRegistry(graphFrom(t, basicDSL), r)
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("expected dependency failure, got %v", err)
			}
		})
	}
}

func TestResourceFailsClosed(t *testing.T) {
	g := graphFrom(t, `{"schema_version":"1.0","workflow_id":"workflow","inputs":{},"outputs":{},"policy":{},`+
		`"nodes":[{"id":"s","type":"start","node_version":"1"},{"id":"m","type":"mcp_tool","node_version":"1",`+
		`"resource_ref":{"resource_id":"r","version":"1","action":"read"}},`+
		`{"id":"e","type":"end","node_version":"1"}],`+
		`"edges":[{"source":"s","target":"m"},{"source":"m","target":"e"}]}`)
	for _, tt := range []struct {
		availability string
		unavailable  bool
	}{{"DISABLED", false}, {"AVAILABLE", true}} {
		t.Run(tt.availability, func(t *testing.T) {
			r := fixtureRegistry()
			r.Items[4].Availability = tt.availability
			issues, err := CheckRegistry(g, r)
			if tt.unavailable {
				if !errors.Is(err, ErrUnavailable) {
					t.Fatal(err)
				}
				return
			}
			if err != nil || len(issues) == 0 {
				t.Fatalf("disabled accepted: %v %v", issues, err)
			}
		})
	}
}
