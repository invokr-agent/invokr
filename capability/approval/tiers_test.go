package approval

import (
	"strings"
	"testing"
)

func TestValidateTierNamesRejectsUnknownPermission(t *testing.T) {
	hint := ValidateTierNames([]string{"read-olny"}, nil)
	if hint == nil || !strings.Contains(hint.Error(), "read-olny") || !strings.Contains(hint.Error(), "read-only") {
		t.Fatalf("--allow read-olny error = %v, want the word and the valid names", hint)
	}
	for _, tier := range []string{"allow", "deny", "anything else"} {
		if ValidateTierNames([]string{tier}, nil) == nil {
			t.Fatalf("--allow %q accepted", tier)
		}
	}
	known := []string{"read-only", "tests", "write", "network", "publish", "dangerous", "mcp_tool", "outside_access", "delegate_task"}
	if err := ValidateTierNames(known, nil); err != nil {
		t.Fatalf("known permissions refused: %v", err)
	}
	// The long tier names behind the short aliases, and an installed toolbox
	// tool's own tier, come from the live tools and stay valid.
	declared := []string{"code_execution", "read_workspace", "artifact_write", "execute_write_command", "execute_network_command", "execute_readonly_command", "web_network", "retrieval_index_write", "acme_deploy"}
	if err := ValidateTierNames(append(known, declared...), declared); err != nil {
		t.Fatalf("declared tier refused: %v", err)
	}
}

func TestEncodePolicyRejectsReservedTiers(t *testing.T) {
	for _, tier := range []string{"allow", "deny", " allow ", "read-only,allow"} {
		if got, err := EncodePolicy(false, []string{tier}); err == nil {
			t.Fatalf("EncodePolicy(--allow %q) = %q, want error", tier, got)
		}
	}
	if got, _ := EncodePolicy(true, nil); !ParsePolicy(got).Approves(Request{Tier: "anything"}) {
		t.Fatal("--allow-all must approve everything")
	}
	got, err := EncodePolicy(false, []string{"read-only"})
	if err != nil || ParsePolicy(got).Approves(Request{Tier: "write_workspace"}) {
		t.Fatalf("read-only policy %q (%v) approved a write", got, err)
	}
	if ParsePolicy(PolicyDeny).Approves(Request{Tier: "deny"}) {
		t.Fatal("deny approved a request")
	}
}
