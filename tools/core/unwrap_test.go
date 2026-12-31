package core

import "testing"

func TestUnwrapArguments(t *testing.T) {
	schema := func(names ...string) map[string]any {
		properties := map[string]any{}
		for _, name := range names {
			properties[name] = map[string]any{"type": "string"}
		}
		return map[string]any{"type": "object", "properties": properties}
	}
	const inner = `{"path":"a"}`
	for _, tc := range []struct {
		name, args, want string
		schema           map[string]any
	}{
		{name: "object", args: `{"arguments":{"path":"a"}}`, want: inner},
		{name: "string", args: `{"arguments":"{\"path\":\"a\"}"}`, want: inner},
		{name: "with the tool's name", args: `{"name":"edit","arguments":{"path":"a"}}`, want: inner},
		{name: "once only", args: `{"arguments":{"arguments":{"path":"a"}}}`, want: `{"arguments":{"path":"a"}}`},
		{name: "another name", args: `{"name":"read","arguments":{"path":"a"}}`},
		{name: "another key", args: `{"path":"b","arguments":{"path":"a"}}`},
		{name: "not an object", args: `{"arguments":["a"]}`},
		{name: "null", args: `{"arguments":null}`},
		{name: "string without JSON", args: `{"arguments":"{path"}`},
		{name: "plain", args: inner},
		{name: "no arguments", args: ``},
		{name: "tool has the parameter", args: `{"arguments":{"path":"a"}}`, schema: schema("arguments")},
		{name: "tool declares nothing", args: `{"arguments":{"path":"a"}}`, schema: schema()},
	} {
		if tc.schema == nil {
			tc.schema = schema("path")
		}
		if tc.want == "" {
			tc.want = tc.args
		}
		call := &ToolCall{Name: "edit", Arguments: []byte(tc.args), Managed: true}
		got := UnwrapArguments(call, tc.schema)
		if string(got.Arguments) != tc.want || !got.Managed || got.Name != "edit" || string(call.Arguments) != tc.args {
			t.Errorf("%s: %s", tc.name, got.Arguments)
		}
	}
}
