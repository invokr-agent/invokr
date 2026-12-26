package shell

import "testing"

// A command stays read-only only while the line leaves its tools and their
// options alone.
func TestPolicyAsksForToolchainSettings(t *testing.T) {
	for _, line := range []string{
		"GOFLAGS=-toolexec=x go vet ./...",
		"GOFLAGS='-mod=mod -vettool=x' go vet ./...",
		"GOFLAGS=\"-v '-toolexec=x y'\" go list ./...",
		"GOFLAGS=-exec=x go vet ./...",
		"GOFLAGS+=-toolexec=x go vet ./...",
		"cd app && GOFLAGS=--toolexec=x go vet ./...",
		"go vet --toolexec=x ./...",
		"go vet --vettool x ./...",
		"go vet -fix ./...",
		"GOCACHEPROG=x go vet ./...",
		"GOENV=./env go vet ./...",
		"GOROOT=./r go vet ./...",
		"GOTOOLCHAIN=x go version",
		"CC=x go vet ./...",
		"CGO_CFLAGS=-B. go vet ./...",
		"export CC=x; go vet ./...",
		"for CC in x; do go vet ./...; done",
		"cd app; CC=x go vet ./...",
	} {
		pol, err := classify(t, line)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if pol.tier == shellTierReadonly || len(pol.reasons) == 0 {
			t.Errorf("%q = %q %v, want a question with a reason", line, pol.tier, pol.reasons)
		}
	}
	if tier := classifyShellCommand("npm", []string{"config", "set", "a=b"}); tier != shellTierWrite {
		t.Errorf("npm config = %q", tier)
	}
	if tier := classifyShellCommand("cargo", []string{"check", "--config", "x.toml"}); tier != shellTierWrite {
		t.Errorf("cargo --config = %q", tier)
	}
	for _, line := range []string{
		"GOFLAGS=-v go vet ./...; export GOFLAGS=-toolexec=x; go vet ./...",
		"GOFLAGS=-v go vet ./...; GOFLAGS=$X go vet ./...",
	} {
		if _, err := classify(t, line); err == nil {
			t.Errorf("%q: a checked prefix must not cover a later assignment", line)
		}
	}
	for _, line := range []string{
		"GOFLAGS=-mod=mod go vet ./...",
		"GOFLAGS='-mod=vendor -tags=a,b' go list ./...",
		"GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go vet ./...",
		"GOCACHE=/tmp/c go vet ./...",
		"X=1 ls",
	} {
		if pol, err := classify(t, line); err != nil || pol.tier != shellTierReadonly {
			t.Errorf("%q = %q, %v, want read-only", line, pol.tier, err)
		}
	}
}
