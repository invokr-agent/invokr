package approval

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/constants"
)

type modeApprover func(context.Context, Request) (Decision, error)

func (f modeApprover) RequestApproval(ctx context.Context, req Request) (Decision, error) {
	return f(ctx, req)
}

func TestModeAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		mode                         Mode
		req                          Request
		ask, publish, prompt, denied bool
		network                      bool
	}{
		{"manual-auto", Manual, Request{Writes: true}, false, false, false, false, false},
		{"manual-ask", Manual, Request{Writes: true}, true, false, true, false, false},
		{"auto-edit", Auto, Request{Writes: true, Confined: true}, true, false, false, false, false},
		{"auto-network", Auto, Request{Network: true, Confined: true}, true, false, true, false, false},
		{"auto-network-session", Auto, Request{Network: true, Confined: true}, true, false, false, false, true},
		{"auto-network-config", Auto, Request{Network: true, Confined: true, NetworkPreapproved: true}, true, false, false, false, false},
		{"auto-host", Auto, Request{Writes: true}, false, false, true, false, false},
		{"auto-protected", Auto, Request{Writes: true, Confined: true, Protected: true}, true, false, true, false, false},
		{"auto-publish", Auto, Request{Publishes: true, Network: true, Confined: true}, true, false, true, false, false},
		{"auto-publish-enabled", Auto, Request{Publishes: true, Network: true, Confined: true}, true, true, false, false, false},
		{"plan-read", Plan, Request{ReadOnly: true}, true, false, false, false, false},
		{"plan-check", Plan, Request{Confined: true}, true, false, false, false, false},
		{"plan-network", Plan, Request{Confined: true, Network: true}, false, false, true, false, false},
		{"plan-write", Plan, Request{Confined: true, Writes: true}, false, false, false, true, false},
		{"plan-host", Plan, Request{}, false, false, false, true, false},
		{"plan-publish", Plan, Request{Confined: true, Publishes: true}, true, true, false, true, false},
		{"yolo", YOLO, Request{Writes: true, Publishes: true, Protected: true}, true, false, false, false, false},
		{"manual-outside", Manual, Request{ReadOnly: true, Outside: true}, true, false, true, false, false},
		{"auto-outside", Auto, Request{ReadOnly: true, Outside: true}, true, false, true, false, false},
		{"plan-outside", Plan, Request{ReadOnly: true, Outside: true}, true, false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := NewPolicy(tc.mode, tc.publish)
			policy.SetAutoNetwork(tc.network)
			ctx, done := policy.Begin(context.Background(), tc.req)
			defer done()
			called := false
			approver := modeApprover(func(_ context.Context, req Request) (Decision, error) {
				called = true
				if !req.PolicyChecked {
					t.Error("queue could bypass the scoped prompt")
				}
				return Decision{Approved: true}, nil
			})
			handled, err := Authorize(ctx, approver, tc.req, tc.ask)
			if !handled || (err != nil) != tc.denied || called != tc.prompt {
				t.Fatalf("handled=%v err=%v prompted=%v", handled, err, called)
			}
		})
	}
}

func TestModesDenyAutomaticCallsAndFailClosedOnRuleLoad(t *testing.T) {
	for _, mode := range []Mode{Manual, Auto, Plan, YOLO} {
		t.Run(string(mode), func(t *testing.T) {
			store := newTestStore(t)
			mustAdd(t, store, denial(t, "git status*"))
			p := NewPolicy(mode, true)
			p.SetStore(store, nil)
			req := Request{Tool: "shell", Subject: "git status", ReadOnly: true, Confined: true}
			ctx, done := p.Begin(context.Background(), req)
			defer done()
			if _, err := Authorize(ctx, nil, req, false); err == nil {
				t.Fatal("denial bypassed")
			}
			p.SetStore(nil, errors.New("corrupt rules"))
			if _, err := Authorize(ctx, nil, req, false); (err != nil) != (mode != Manual) {
				t.Fatalf("unexpected unreadable-rules result: %v", err)
			}
		})
	}
}

func TestPendingApprovalSurvivesPublishingChange(t *testing.T) {
	p := NewPolicy(Auto, false)
	req := Request{Tool: "shell", Subject: "git push", Publishes: true, Confined: true}
	ctx, done := p.Begin(context.Background(), req)
	defer done()
	a := modeApprover(func(context.Context, Request) (Decision, error) {
		p.SetPublishing(true)
		return Decision{Approved: true}, nil
	})
	if _, err := Authorize(ctx, a, req, true); err != nil {
		t.Fatal(err)
	}
}

func TestPendingApprovalCannotCrossModeChange(t *testing.T) {
	p := NewPolicy(Manual, false)
	req := Request{Tool: "edit", Subject: "a.go", Writes: true, Confined: true}
	ctx, done := p.Begin(context.Background(), req)
	defer done()
	approver := modeApprover(func(context.Context, Request) (Decision, error) {
		if err := p.SetMode(Plan); err != nil {
			t.Fatal(err)
		}
		return Decision{Approved: true}, nil
	})
	if _, err := Authorize(ctx, approver, req, true); err == nil {
		t.Fatal("stale write approved after switching Plan")
	}
}

// A pinned turn's tools see a Manual policy, but the human's mode still owns
// the recheck: switching to Plan mid-call must stop the write.
func TestPinnedApprovalCannotCrossHostModeChange(t *testing.T) {
	p := NewPolicy(Auto, false)
	req := Request{Tool: "edit", Subject: "a.go", Writes: true, Confined: true}
	ctx, done := p.Begin(Pin(context.Background()), req)
	defer done()
	approver := modeApprover(func(context.Context, Request) (Decision, error) {
		if err := p.SetMode(Plan); err != nil {
			t.Fatal(err)
		}
		return Decision{Approved: true}, nil
	})
	if _, err := Authorize(ctx, approver, req, true); err == nil {
		t.Fatal("a pinned write survived the host switching to Plan")
	}
}

// A pinned call occupies the host policy's activity count: counting it on the
// throwaway policy hides it from the mode-switch warning and leaves the
// release decrementing a counter that was never raised.
func TestPinnedCallCountsOnTheHostPolicy(t *testing.T) {
	p := NewPolicy(Auto, false)
	_, done := p.Begin(Pin(context.Background()), Request{Tool: "shell", Subject: "git status"})
	if p.PriorWork() != 1 {
		t.Fatalf("a pinned call left the host counting %d, want 1", p.PriorWork())
	}
	done()
	if p.PriorWork() != 0 {
		t.Fatalf("after release the host counts %d, want 0", p.PriorWork())
	}
}

// A standing grant covers an outside read in every mode, but only when it
// covers each path; nothing else approves one without asking.
func TestOutsideReadNeedsGrantCoveringEveryPath(t *testing.T) {
	store := newTestStore(t)
	grant := testGrant(t, "/src/other/*")
	grant.Tool = "outside_read"
	mustAdd(t, store, grant)
	for _, mode := range []Mode{Manual, Auto, Plan} {
		p := NewPolicy(mode, false)
		p.SetStore(store, nil)
		for paths, wantPrompt := range map[string]bool{"/src/other/a.md": false, "/src/other/a.md /etc/hosts": true} {
			req := Request{Tool: "outside_read", ReadOnly: true, Outside: true, SubjectIsPathList: true, Subject: paths, Paths: strings.Fields(paths)}
			ctx, done := p.Begin(context.Background(), req)
			prompted := false
			a := modeApprover(func(context.Context, Request) (Decision, error) {
				prompted = true
				return Decision{Approved: true}, nil
			})
			_, err := Authorize(ctx, a, req, true)
			done()
			if err != nil || prompted != wantPrompt {
				t.Fatalf("%s %q: err=%v prompted=%v", mode, paths, err, prompted)
			}
		}
	}
}

func TestProtectedApprovalIsOneOperationAndOverridesStandingAllow(t *testing.T) {
	store := newTestStore(t)
	grant := testGrant(t, ".invokr/*")
	grant.Tool = "edit"
	mustAdd(t, store, grant)
	p := NewPolicy(Auto, false)
	p.SetStore(store, nil)
	req := Request{Tool: "edit", Subject: ".invokr/config.json", Writes: true, Confined: true, Protected: true}
	count := 0
	a := modeApprover(func(context.Context, Request) (Decision, error) { count++; return Decision{Approved: true}, nil })
	for range 2 {
		ctx, done := p.Begin(context.Background(), req)
		_, err := Authorize(ctx, a, req, true)
		done()
		if err != nil {
			t.Fatal(err)
		}
	}
	if count != 2 || len(store.List()) != 1 {
		t.Fatalf("approvals=%d, stored rules=%d", count, len(store.List()))
	}
}

func TestModeConcurrencyAndRetainedWork(t *testing.T) {
	p := NewPolicy(Auto, false)
	ctx, done := p.Begin(context.Background(), Request{})
	release := Retain(ctx)
	done()
	if err := p.SetMode(Plan); err != nil {
		t.Fatal(err)
	}
	if p.PriorWork() != 1 {
		t.Fatal("background work lost")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				_ = p.SetMode(Auto)
				_ = p.SetMode(Plan)
				_ = p.Mode()
				_ = p.PriorWork()
			}
		})
	}
	wg.Wait()
	release()
	release()
	if p.PriorWork() != 0 {
		t.Fatal("retained work not released")
	}
	if err := NewPolicy(YOLO, false).SetMode(Manual); err == nil {
		t.Fatal("YOLO switched without restart")
	}
}

func TestStructuredDenialPathsKeepSpaces(t *testing.T) {
	s := newTestStore(t)
	g := denial(t, "secret file")
	g.Tool = "apply_patch"
	mustAdd(t, s, g)
	d, ok := s.DenyOnly(Request{Tool: "apply_patch", Subject: "secret file public", Paths: []string{"secret file", "public"}, SubjectIsPathList: true})
	if !ok || d.Approved {
		t.Fatal("structured denied path split at whitespace")
	}
}

func TestPinnedTurnApprovals(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		mode                  Mode
		req                   Request
		ask, publish, network bool
		rule                  string
		prompt, denied        bool
	}{
		{"yolo-asks", YOLO, Request{Writes: true, Publishes: true, Protected: true}, true, false, false, "", true, false},
		{"auto-confined-asks", Auto, Request{Writes: true, Confined: true}, true, false, false, "", true, false},
		{"auto-network-toggle-asks", Auto, Request{Network: true, Confined: true}, true, false, true, "", true, false},
		{"auto-publish-asks", Auto, Request{Publishes: true, Network: true, Confined: true}, true, true, false, "", true, false},
		{"standing-grant-asks", Auto, Request{Tool: "shell", Subject: "git status", Confined: true}, true, false, false, "grant", true, false},
		{"standing-denial-denies", Manual, Request{Tool: "shell", Subject: "git status", ReadOnly: true, Confined: true}, true, false, false, "deny", false, true},
		{"plan-write-blocked", Plan, Request{Confined: true, Writes: true}, true, false, false, "", false, true},
		{"plan-read-runs", Plan, Request{ReadOnly: true}, true, false, false, "", false, false},
		{"read-tier-runs", Auto, Request{Tool: "shell", Tier: string(constants.ShellTierReadonly), Confined: true, Writes: true}, true, false, false, "", false, false},
		{"network-read-asks", Auto, Request{ReadOnly: true, Network: true}, true, false, false, "", true, false},
		{"outside-read-asks", Auto, Request{ReadOnly: true, Outside: true}, true, false, false, "", true, false},
		{"opaque-read-asks", Auto, Request{Tier: string(constants.ShellTierReadonly), RequiresScopedApproval: true}, true, false, false, "", true, false},
		{"automatic-runs", YOLO, Request{ReadOnly: true}, false, false, false, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPolicy(tc.mode, tc.publish)
			p.SetAutoNetwork(tc.network)
			if tc.rule != "" {
				s := newTestStore(t)
				g := testGrant(t, "git status*")
				if tc.rule == "deny" {
					g = denial(t, "git status*")
				}
				mustAdd(t, s, g)
				p.SetStore(s, nil)
			}
			ctx, done := p.Begin(Pin(context.Background()), tc.req)
			defer done()
			called, checked := false, false
			approver := modeApprover(func(_ context.Context, req Request) (Decision, error) {
				called, checked = true, req.PolicyChecked
				return Decision{Approved: true}, nil
			})
			_, err := Authorize(ctx, approver, tc.req, tc.ask)
			if (err != nil) != tc.denied || called != tc.prompt {
				t.Fatalf("err=%v prompted=%v, want denied=%v prompted=%v", err, called, tc.denied, tc.prompt)
			}
			if tc.prompt && !checked {
				t.Fatal("a pinned request could be auto-decided by the queue's standing grants")
			}
			if p.Mode() != tc.mode {
				t.Fatalf("pinning changed the session mode to %s", p.Mode())
			}
		})
	}
}

// relay.chat_follows_mode says the chat account is as trusted as the keyboard, so
// a chat turn answers to the session's own policy. Plan's block and standing
// denials refuse in either setting.
func TestPinnedTurnFollowsSessionMode(t *testing.T) {
	for _, tc := range []struct {
		name           string
		mode           Mode
		req            Request
		follows        bool
		prompt, denied bool
	}{
		{"auto-write-follows", Auto, Request{Tool: "edit", Subject: "a.go", Writes: true, Confined: true}, true, false, false},
		{"auto-write-pinned-asks", Auto, Request{Tool: "edit", Subject: "a.go", Writes: true, Confined: true}, false, true, false},
		{"plan-write-blocked", Plan, Request{Tool: "edit", Subject: "a.go", Writes: true, Confined: true}, true, false, true},
		{"plan-write-blocked-pinned", Plan, Request{Tool: "edit", Subject: "a.go", Writes: true, Confined: true}, false, false, true},
		{"denied-push-follows", Auto, Request{Tool: "shell", Subject: "git push origin", Writes: true, Publishes: true, Network: true, Confined: true}, true, false, true},
		{"denied-push-pinned", Auto, Request{Tool: "shell", Subject: "git push origin", Writes: true, Publishes: true, Network: true, Confined: true}, false, false, true},
		{"grant-answers-follows", Auto, Request{Tool: "shell", Subject: "git status", Confined: true}, true, false, false},
		{"grant-ignored-pinned", Auto, Request{Tool: "shell", Subject: "git status", Confined: true}, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPolicy(tc.mode, true)
			p.SetChatFollowsMode(tc.follows)
			s := newTestStore(t)
			mustAdd(t, s, denial(t, "git push*"))
			mustAdd(t, s, testGrant(t, "git status*"))
			p.SetStore(s, nil)
			ctx, done := p.Begin(Pin(context.Background()), tc.req)
			defer done()
			called := false
			approver := modeApprover(func(context.Context, Request) (Decision, error) {
				called = true
				return Decision{Approved: true}, nil
			})
			_, err := Authorize(ctx, approver, tc.req, true)
			if (err != nil) != tc.denied || called != tc.prompt {
				t.Fatalf("err=%v prompted=%v, want denied=%v prompted=%v", err, called, tc.denied, tc.prompt)
			}
			if p.Mode() != tc.mode {
				t.Fatalf("the session mode became %s", p.Mode())
			}
		})
	}
}

// A grant answers an installed tool's network prompt in Auto, within its own limits.
func TestGrantCoversInstalledToolInAutoAndManual(t *testing.T) {
	const args = `{"expression":"2+2"}`
	base := Request{Tool: "calculate", Tier: "read", Subject: args, Confined: true, Network: true, NetworkGrantable: true}
	for name, tc := range map[string]struct {
		grant          func(*Grant)
		req            func(*Request)
		prompt, denied bool
	}{
		"same call":       {},
		"other arguments": {req: func(r *Request) { r.Subject = `{"expression":"3+3"}` }, prompt: true},
		"longer":          {req: func(r *Request) { r.Subject = args + " x" }, prompt: true},
		"other tool":      {req: func(r *Request) { r.Tool = "weather" }, prompt: true},
		"other tier":      {req: func(r *Request) { r.Tier = "read, network" }, prompt: true},
		"expired":         {grant: func(g *Grant) { g.ExpiresAt = time.Now().Add(-time.Minute) }, prompt: true},
		"other project":   {grant: func(g *Grant) { g.Workspace = "/other" }, prompt: true},
		"denied":          {grant: func(g *Grant) { g.Deny = true }, denied: true},
	} {
		for _, mode := range []Mode{Manual, Auto} {
			t.Run(name+"/"+string(mode), func(t *testing.T) {
				pattern, ok := DerivePattern(args)
				if !ok {
					t.Fatal("no pattern")
				}
				grant := Grant{Tool: "calculate", Tier: "read", ArgPattern: pattern, Scope: ScopeWorkspace, ExpiresAt: time.Now().Add(time.Hour)}
				req := base
				if tc.grant != nil {
					tc.grant(&grant)
				}
				if tc.req != nil {
					tc.req(&req)
				}
				store := newTestStore(t)
				store.SetWorkspace("/project")
				mustAdd(t, store, grant)
				if prompted, err := authorizeWith(t, mode, store, req); prompted != tc.prompt || (err != nil) != tc.denied {
					t.Fatalf("prompted=%v err=%v", prompted, err)
				}
			})
		}
	}
	store := newTestStore(t)
	mustAdd(t, store, Grant{Tool: "calculate", ArgPattern: args, ExpiresAt: time.Now().Add(time.Hour)})
	for name, change := range map[string]func(*Request){
		"network not grantable": func(r *Request) { r.NetworkGrantable = false },
		"always_ask":            func(r *Request) { r.RequiresScopedApproval = true },
		"protected":             func(r *Request) { r.Protected = true },
		"publishes":             func(r *Request) { r.Publishes = true },
	} {
		req := base
		change(&req)
		if prompted, err := authorizeWith(t, Auto, store, req); !prompted || err != nil {
			t.Errorf("%s: prompted=%v err=%v, want a prompt", name, prompted, err)
		}
	}
	base.AlwaysAsk = true
	if prompted, err := authorizeWith(t, Manual, store, base); !prompted || err != nil {
		t.Errorf("always_ask in Manual: prompted=%v err=%v, want a prompt", prompted, err)
	}
}

func authorizeWith(t *testing.T, mode Mode, store *Store, req Request) (prompted bool, err error) {
	t.Helper()
	p := NewPolicy(mode, false)
	p.SetStore(store, nil)
	ctx, done := p.Begin(context.Background(), req)
	defer done()
	_, err = Authorize(ctx, modeApprover(func(context.Context, Request) (Decision, error) {
		prompted = true
		return Decision{Approved: true}, nil
	}), req, true)
	return prompted, err
}
