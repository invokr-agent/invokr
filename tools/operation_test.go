package tools

import (
	"testing"

	"github.com/invokr-agent/invokr/tools/core"
)

func TestOperationNamesTheAction(t *testing.T) {
	req := operation(core.ToolSpec{Name: "git_write"}, &core.ToolCall{Arguments: []byte(`{"op":"add","paths":["a.txt"]}`)})
	if req.Summary != "Run git_write add" {
		t.Fatalf("summary = %q", req.Summary)
	}
}
