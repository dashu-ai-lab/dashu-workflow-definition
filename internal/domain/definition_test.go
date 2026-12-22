package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCanonical(t *testing.T) {
	for _, tt := range []struct {
		name, in, want string
		bad            bool
	}{
		{"number equivalence", `{"b":1e1,"a":[-0,12345678901234567890,0.00100]}`,
			`{"a":[0,12345678901234567890,0.001],"b":10}`, false},
		{"duplicates", `{"schema":"1","SCHEMA":"2"}`, "", true},
		{"multiple documents", `{} []`, "", true},
		{"numeric amplification", `1e999999`, "", true},
		{"limits", strings.Repeat("1", 300) + "e100", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			first, err := Canonical([]byte(tt.in))
			if (err != nil) != tt.bad || string(first) != tt.want {
				t.Fatalf("got %s %v", first, err)
			}
			if tt.bad {
				return
			}
			second, err := Canonical(first)
			if err != nil || string(second) != string(first) {
				t.Fatalf("not idempotent: %s %v", second, err)
			}
		})
	}
}

func TestGraphIssues(t *testing.T) {
	nodes := []Node{{ID: "a", Type: "start"}, {ID: "b", Type: "transform"}, {ID: "z", Type: "end"}}
	for _, tt := range []struct {
		name  string
		edges []Edge
		valid bool
	}{
		{"linear", []Edge{{Source: "a", Target: "b"}, {Source: "b", Target: "z"}}, true},
		{"orphan", []Edge{{Source: "a", Target: "z"}}, false},
		{"cycle", []Edge{
			{Source: "a", Target: "b"}, {Source: "b", Target: "b"}, {Source: "b", Target: "z"},
		}, false},
		{"unknown target", []Edge{{Source: "a", Target: "b"}, {Source: "b", Target: "unknown"}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if valid := len(GraphIssues(Graph{Nodes: nodes, Edges: tt.edges})) == 0; valid != tt.valid {
				t.Fatal("topology diagnostic")
			}
		})
	}
}

func TestPrepare(t *testing.T) {
	dsl := `{"schema_version":"1.0","inputs":{},"outputs":{},"policy":{},"nodes":[],"edges":[]}`
	for _, tt := range []struct {
		name, dsl, layout string
		bad               bool
	}{
		{"incomplete graph can be drafted", dsl, `{}`, false},
		{"provided id", strings.Replace(dsl, "{", `{"workflow_id":null,`, 1), `{}`, true},
		{"non object layout", dsl, `null`, true},
		{"unknown field", strings.Replace(dsl, "{", `{"credential":"test",`, 1), `{}`, true},
		{"zoom zero", dsl, `{"viewport":{"x":0,"y":1,"zoom":0}}`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := Prepare(json.RawMessage(tt.dsl), json.RawMessage(tt.layout), "workflow", true)
			if (err != nil) != tt.bad {
				t.Fatalf("unexpected error %v", err)
			}
		})
	}
}
