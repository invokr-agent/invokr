package create_tool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/constants"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/system/toolbox"
)

func TestCreateToolSchemaRequiresCapabilities(t *testing.T) {
	r := &captureCreateToolRegistrar{}
	RegisterCreateToolTool(r, core.CallerDeps{})
	required, ok := r.spec.Parameters["required"].([]string)
	if !ok || !slices.Contains(required, "capabilities") {
		t.Fatalf("create_tool required fields = %v, want capabilities", r.spec.Parameters["required"])
	}
}

type captureCreateToolRegistrar struct{ spec core.ToolSpec }

func (r *captureCreateToolRegistrar) RegisterNative(spec core.ToolSpec, _ core.NativeHandler) {
	r.spec = spec
}
func (*captureCreateToolRegistrar) HasNative(string) bool      { return false }
func (*captureCreateToolRegistrar) NativeSource(string) string { return "" }
func (*captureCreateToolRegistrar) ReplaceNativeToolsBySource(string, []core.DynamicNativeTool) []string {
	return nil
}

func TestInstallStagedToolRollsBackFailedReplacement(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, "demo")
	if err := os.MkdirAll(live, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(live, "main.py"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	missingStage := filepath.Join(root, "missing-stage")
	if _, err := installStagedTool(missingStage, live, true); err == nil {
		t.Fatal("expected missing staging directory to fail")
	}
	data, err := os.ReadFile(filepath.Join(live, "main.py"))
	if err != nil {
		t.Fatalf("previous tool was not restored: %v", err)
	}
	if string(data) != "old" {
		t.Fatalf("restored tool content = %q, want old", data)
	}
}

type countingDispatcher int

func (d *countingDispatcher) Dispatch(_ context.Context, event events.Event) {
	if event.Type == events.EventToolboxRefreshRequested {
		*d++
	}
}

func TestCreateNamesOlderCopyAndSucceeds(t *testing.T) {
	root := t.TempDir()
	backup := filepath.Join(root, ".demo-staging-1-backup")
	secrets := filepath.Join(backup, ".secrets.json")
	if err := errors.Join(os.Mkdir(backup, 0700), os.WriteFile(secrets, []byte("old"), 0600)); err != nil {
		t.Fatal(err)
	}
	var refreshes countingDispatcher
	deps := core.CallerDeps{Dispatcher: &refreshes}
	deps.App.Toolbox.Dir = root
	args := createToolArgs{Name: "demo", Description: "d", Example: "e", PythonSource: "print(1)", Policy: defaultPolicy(core.ToolPolicy{}), Overwrite: true}
	for want := range 2 {
		out, err := executeCreateTool(t.Context(), deps, args)
		if err != nil || !strings.Contains(out, `"notice"`) || !strings.Contains(out, backup) || int(refreshes) != want+1 {
			t.Fatalf("out = %s, err = %v, refreshes = %d; want success, a refresh and a notice naming %s", out, err, refreshes, backup)
		}
		if data, err := os.ReadFile(secrets); err != nil || string(data) != "old" {
			t.Fatalf("old copy changed: %q, %v", data, err)
		}
	}
}

func TestDefaultPolicyFillsOmittedFields(t *testing.T) {
	got := defaultPolicy(core.ToolPolicy{})
	if len(got.Tiers) != 1 || got.Tiers[0] != constants.CodeInterpreterTierReadWorkspace || got.Approval != constants.ApprovalPolicyAsk {
		t.Fatalf("defaultPolicy = %+v", got)
	}
	kept := defaultPolicy(core.ToolPolicy{Tiers: []string{"write_workspace"}, Approval: "auto"})
	if kept.Tiers[0] != "write_workspace" || kept.Approval != "auto" {
		t.Fatalf("defaultPolicy overwrote explicit fields: %+v", kept)
	}
	if err := toolbox.ValidateSpecFields("t", "d", "e", got); err != nil {
		t.Fatalf("defaulted policy fails validation: %v", err)
	}
}
