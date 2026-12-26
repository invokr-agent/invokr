package shell

import (
	"testing"
	"time"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
)

func TestGitLsFilesReads(t *testing.T) {
	for line, want := range map[string]shellTier{
		"git ls-files internal | head -20": shellTierReadonly,
		"git ls-files --output=x":          shellTierWrite,
		"git ls-files > x":                 shellTierWrite,
		"git update-index --refresh":       shellTierWrite,
	} {
		if pol, err := classify(t, line); err != nil || pol.tier != want {
			t.Errorf("%q = %q, %v, want %q", line, pol.tier, err, want)
		}
	}
}

func TestGrantCoversTheCommandPipedIntoAReader(t *testing.T) {
	ruled := func(deny bool, line string) bool {
		store := approval.NewStore("")
		if _, err := store.Add(approval.Grant{Tool: "shell", ArgPattern: "go test *", Deny: deny, Scope: approval.ScopeGlobal, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		decision := modeShellApproval(config.ShellConfig{}, preparedShellCommand{mode: approval.Manual, line: line, tier: shellTierWrite})
		if decision.Request == nil {
			t.Fatalf("%q: no request: %+v", line, decision)
		}
		_, ok := store.Decide(*decision.Request)
		return ok
	}
	for _, line := range []string{
		"go test ./...",
		"go test ./internal/store | tail -30",
		"go test ./... | head -n 5",
		`go test ./... | grep -E "FAIL|ok"`,
		"go test -v ./... | wc -l",
		"go test ./... 2>&1 | tail -30",
	} {
		if !ruled(false, line) || !ruled(true, line) {
			t.Errorf("%q: the rule for go test must hold", line)
		}
	}
	for _, line := range []string{
		"go test ./... > out.txt",
		"go test ./... 2>&1",
		"go test ./... 2>file | tail",
		"go test ./... >&file | tail",
		"go test ./... 2>&1 > file | tail",
		"go test ./... > file 2>&1 | tail",
		"go test ./... 2>&1 2>file | tail",
		"go test ./... 2>&3 | tail",
		"go test ./... 1>&2 | tail",
		"2>&1 go test ./... | tail",
		"go test 2>&1 ./... | tail",
		"go test ./... 2>&1 | tail 2>&1",
		"go test ./... 2>&1 | tail > file",
		"go test ./... 2>&1 | sh",
		"go test $(rm x) 2>&1 | tail",
		"go test ./... 2>&1 | tail; rm x",
		"go test ./... |& tail -30",
		"go test ./... | tail -30 > out.txt",
		"go test ./... | tee out.txt",
		"go test ./... | sort -o out.txt",
		"go test ./... | sh",
		"go test ./... | xargs rm",
		"go test ./... | grep x | sh",
		"go test ./... | grep x | tail",
		"go test ./... | tail /etc/passwd",
		"go test ./... | grep -f/etc/passwd x",
		"go test ./... | grep x *",
		"go test ./... | grep $X",
		"go test ./... | grep $(rm x)",
		"go test ./... | X=1 tail",
		"go test ./... | tail; rm x",
		"go test ./... | tail && rm x",
		"go test ./... | tail\nrm x",
		"go test ./... | tail &",
		"go test $(rm x) | tail",
		"go test ./... | { tail; rm x; }",
		"(go test ./...; rm x) | tail",
		"rm x; go test ./... | tail",
		"rm x | tail",
	} {
		if ruled(false, line) {
			t.Errorf("%q: the grant for go test must not cover it", line)
		}
	}
}
