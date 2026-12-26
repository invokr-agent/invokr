package git_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/core/sandbox"
)

// approverFunc answers a request after looking at it.
type approverFunc func(approval.Request) bool

func (f approverFunc) RequestApproval(_ context.Context, req approval.Request) (approval.Decision, error) {
	return approval.Decision{Approved: f(req), Reason: "no"}, nil
}

func writeIn(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCommitWithPathsAsksOnceAndListsEveryFile(t *testing.T) {
	repo := newRepo(t)
	gitIn(t, repo, "add", "b.txt")
	writeIn(t, repo, "new file.txt", "new\n")
	a := &recordingApprover{approve: true}
	if _, err := pushCall(t, repo, approval.Manual, a, `{"op":"commit","paths":["a.txt","new file.txt"],"message":"both"}`); err != nil {
		t.Fatal(err)
	}
	if len(a.asked) != 1 {
		t.Fatalf("asked %d times, want once", len(a.asked))
	}
	for _, want := range []string{"M  a.txt", "M  b.txt", "A  new file.txt"} {
		if !strings.Contains(a.asked[0].Preview, want) || !strings.Contains(a.asked[0].Details, want) {
			t.Errorf("%q is not shown: %q", want, a.asked[0].Preview)
		}
	}
	if got := gitIn(t, repo, "show", "--name-only", "--format=%s"); got != "both\n\na.txt\nb.txt\nnew file.txt" {
		t.Errorf("commit = %q", got)
	}
}

func TestCommitShowsWhatIsStaged(t *testing.T) {
	repo := newRepo(t)
	gitIn(t, repo, "add", "b.txt")
	a := &recordingApprover{}
	if _, err := pushCall(t, repo, approval.Manual, a, `{"op":"commit","message":"one"}`); err == nil {
		t.Fatal("a refused commit went through")
	}
	if p := a.asked[0].Preview; !strings.Contains(p, "M  b.txt") || strings.Contains(p, "a.txt") {
		t.Errorf("preview = %q, want the staged file only", p)
	}
}

// What changed while the question was open was never shown, so it must not be
// committed under that answer.
func TestCommitRefusesFilesChangedDuringTheQuestion(t *testing.T) {
	for args, change := range map[string]func(string){
		`{"op":"commit","message":"m"}`:                   func(repo string) { gitIn(t, repo, "add", "a.txt") },
		`{"op":"commit","paths":["a.txt"],"message":"m"}`: func(repo string) { writeIn(t, repo, "a.txt", "other\n") },
		`{"op":"commit","paths":["."],"message":"m"}`:     func(repo string) { writeIn(t, repo, "late.txt", "late\n") },
	} {
		repo := newRepo(t)
		gitIn(t, repo, "add", "b.txt")
		ctx, done := approval.NewPolicy(approval.Manual, false).Begin(context.Background(), approval.Request{Tool: "git_write"},
			approverFunc(func(approval.Request) bool { change(repo); return true }))
		_, err := newCaller(t, repo).HandleCall(ctx, &core.ToolCall{Name: "git_write", Arguments: json.RawMessage(args)})
		done()
		if err == nil || !strings.Contains(err.Error(), "changed after") {
			t.Errorf("%s: err = %v", args, err)
		}
		if got := gitIn(t, repo, "log", "--format=%s"); got != "initial" {
			t.Errorf("%s: committed anyway: %q", args, got)
		}
	}
}

// The two commands in one question are still each under the standing rules.
func TestCommitWithPathsKeepsStandingRules(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		deny    bool
		asked   int
	}{{"git add *", true, 0}, {"git commit *", true, 0}, {"git add *", false, 1}, {"git commit *", false, 1}} {
		store := approval.NewStore("")
		if _, err := store.Add(approval.Grant{Tool: "git_write", ArgPattern: tc.pattern, Deny: tc.deny, Scope: approval.ScopeGlobal, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		policy := approval.NewPolicy(approval.Manual, false)
		policy.SetStore(store, nil)
		a := &recordingApprover{}
		ctx, done := policy.Begin(context.Background(), approval.Request{Tool: "git_write"}, a)
		_, err := newCaller(t, newRepo(t)).HandleCall(ctx, &core.ToolCall{Name: "git_write", Arguments: json.RawMessage(`{"op":"commit","paths":["a.txt"],"message":"m"}`)})
		done()
		if err == nil || len(a.asked) != tc.asked {
			t.Errorf("%+v: asked %d times, err = %v", tc, len(a.asked), err)
		}
	}
}

// In Auto the only question is about what the sandbox cannot lock; it shows the
// files too, and one answer covers staging and committing.
func TestCommitInAutoAsksOnceAndShowsTheFiles(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("namespace sandbox unavailable")
	}
	repo := newRepo(t) // has no .invokr, which cannot be locked
	a := &recordingApprover{approve: true}
	if _, err := pushCall(t, repo, approval.Auto, a, `{"op":"commit","paths":["a.txt"],"message":"auto"}`); err != nil {
		t.Fatal(err)
	}
	if len(a.asked) != 1 || !strings.Contains(a.asked[0].Preview, "M  a.txt") {
		t.Fatalf("asked %+v, want one question with the files", a.asked)
	}
	if got := gitIn(t, repo, "show", "--name-only", "--format=%s"); got != "auto\n\na.txt" {
		t.Errorf("commit = %q", got)
	}
}
