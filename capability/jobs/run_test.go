package jobs_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/capability/jobs"
	sqlitepkg "github.com/invokr-agent/invokr/capability/memory/sqlite"
	"github.com/invokr-agent/invokr/platform/turn"
)

type fakeSession struct {
	resp    turn.AgentResponse
	err     error
	approve bool // when set, request one approval from the broker before replying
	broker  *approval.Broker
	decided *approval.Decision
}

func (f *fakeSession) Send(ctx context.Context, prompt string) (turn.AgentResponse, error) {
	if f.approve {
		d, err := f.broker.RequestApproval(ctx, approval.Request{Tool: "shell", Tier: "execute_readonly_command"})
		var denied *approval.DeniedError
		if err != nil && !errors.As(err, &denied) {
			return turn.AgentResponse{}, err
		}
		f.decided = &d
	}
	return f.resp, f.err
}

func newRunStore(t *testing.T) *jobs.Store {
	t.Helper()
	db, err := sqlitepkg.InitDbAtPath(":memory:")
	if err != nil {
		t.Fatalf("InitDbAtPath: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return jobs.NewStore(db)
}

func addRunJob(t *testing.T, store *jobs.Store, policy string) jobs.Job {
	t.Helper()
	job, err := store.Add(context.Background(), "run-job", "* * * * *", "say hello", policy)
	if err != nil {
		t.Fatalf("store.Add: %v", err)
	}
	return job
}

func lastStatus(t *testing.T, store *jobs.Store) string {
	t.Helper()
	got, err := store.GetByName(context.Background(), "run-job")
	if err != nil {
		t.Fatalf("GetByName: %v", err)
	}
	if got.LastStatus == nil {
		t.Fatal("expected LastStatus to be set")
	}
	return *got.LastStatus
}

func TestRun_OKRecordsStatus(t *testing.T) {
	store := newRunStore(t)
	job := addRunJob(t, store, "deny")
	session := &fakeSession{resp: turn.AgentResponse{Message: "hello"}}

	answer, err := jobs.Run(context.Background(), session, approval.NewBroker(), store, job, jobs.RunOptions{})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if answer != "hello" {
		t.Fatalf("Run returned answer %q, want the model's answer", answer)
	}
	if got := lastStatus(t, store); got != "ok" {
		t.Fatalf("expected LastStatus=ok, got %q", got)
	}
}

func TestRun_SendErrorRecordsTruncatedStatus(t *testing.T) {
	store := newRunStore(t)
	job := addRunJob(t, store, "deny")
	session := &fakeSession{err: errors.New(strings.Repeat("界", 300))}

	if _, err := jobs.Run(context.Background(), session, approval.NewBroker(), store, job, jobs.RunOptions{}); err == nil {
		t.Fatal("expected Run to return the send error")
	}
	status := lastStatus(t, store)
	if !strings.HasPrefix(status, "error: ") {
		t.Fatalf("expected LastStatus prefix 'error: ', got %q", status)
	}
	if !utf8.ValidString(status) || utf8.RuneCountInString(status) > 255 {
		t.Fatalf("expected valid UTF-8 status of at most 255 runes, got %q", status)
	}
}

func TestRun_FailOnToolError(t *testing.T) {
	store := newRunStore(t)
	job := addRunJob(t, store, "deny")
	session := &fakeSession{resp: turn.AgentResponse{
		ToolFailures: []turn.ToolOutcome{{Tool: "shell", Kind: turn.OutcomeKindError, Detail: "boom"}},
	}}

	_, err := jobs.Run(context.Background(), session, approval.NewBroker(), store, job, jobs.RunOptions{FailOnToolError: true})
	if err == nil {
		t.Fatal("expected Run to fail when FailOnToolError is set and failures exist")
	}
	if got := lastStatus(t, store); !strings.Contains(got, "tool failure") {
		t.Fatalf("expected LastStatus to mention tool failures, got %q", got)
	}
}

func TestRun_DenialRecordedWithoutFailOnToolError(t *testing.T) {
	store := newRunStore(t)
	job := addRunJob(t, store, "deny")
	session := &fakeSession{resp: turn.AgentResponse{
		ToolFailures: []turn.ToolOutcome{{Tool: "shell", Kind: turn.OutcomeKindDenied, Detail: "job policy deny"}},
	}}

	if _, err := jobs.Run(context.Background(), session, approval.NewBroker(), store, job, jobs.RunOptions{}); err == nil {
		t.Fatal("expected unattended tool denial to fail the job")
	}
	if got := lastStatus(t, store); got != "denied: shell: job policy deny" {
		t.Fatalf("expected recorded denial, got %q", got)
	}
}

func TestRun_DrainsApprovalsPerPolicy(t *testing.T) {
	for policy, want := range map[string]bool{"allow": true, "deny": false, "read-only": true, "write_workspace": false} {
		store := newRunStore(t)
		job, err := store.Add(context.Background(), "run-job", "* * * * *", "p", policy)
		if err != nil {
			t.Fatalf("store.Add: %v", err)
		}
		broker := approval.NewBroker()
		session := &fakeSession{approve: true, broker: broker}

		if _, err := jobs.Run(context.Background(), session, broker, store, job, jobs.RunOptions{}); err != nil {
			t.Fatalf("Run(%s) returned error: %v", policy, err)
		}
		if session.decided == nil {
			t.Fatalf("Run(%s): approval request was not decided", policy)
		}
		if session.decided.Approved != want {
			t.Fatalf("Run(%s): approved=%v, want %v", policy, session.decided.Approved, want)
		}
	}
}

// A run cut off by a budget limit is not a completion. Its status says why
// it stopped, its text still comes back for the caller to print, and the
// error is not the chained turn.RunUnfinished: `jobs run` keeps exit code 1
// where `exec` would return 3.
func TestRun_UnfinishedRunReturnsAnswerAndRecordsStatus(t *testing.T) {
	store := newRunStore(t)
	job := addRunJob(t, store, "deny")
	session := &fakeSession{resp: turn.AgentResponse{Message: "three open issues", StopReason: "step_limit"}}

	answer, err := jobs.Run(context.Background(), session, approval.NewBroker(), store, job, jobs.RunOptions{})
	if err == nil {
		t.Fatal("expected a cut-off run to fail")
	}
	if !strings.Contains(err.Error(), "run not finished: step_limit") {
		t.Fatalf("error = %v, want it to name the stop reason", err)
	}
	var unfinished *turn.RunUnfinished
	if errors.As(err, &unfinished) {
		t.Fatal("Run leaked turn.RunUnfinished, which main turns into exit code 3")
	}
	if answer != "three open issues" {
		t.Fatalf("answer = %q, want the text the run has", answer)
	}
	if got := lastStatus(t, store); got != "error: run not finished: step_limit" {
		t.Fatalf("LastStatus = %q, want the stop reason", got)
	}
}

// A refused call explains the run better than the budget that stopped it.
func TestRun_DenialReportedBeforeStopReason(t *testing.T) {
	store := newRunStore(t)
	job := addRunJob(t, store, "deny")
	session := &fakeSession{resp: turn.AgentResponse{
		Message:      "partial",
		StopReason:   "step_limit",
		ToolFailures: []turn.ToolOutcome{{Tool: "shell", Kind: turn.OutcomeKindDenied, Detail: "job policy deny"}},
	}}

	answer, err := jobs.Run(context.Background(), session, approval.NewBroker(), store, job, jobs.RunOptions{})
	if err == nil {
		t.Fatal("expected a refused call to fail the job")
	}
	if got := lastStatus(t, store); got != "denied: shell: job policy deny" {
		t.Fatalf("LastStatus = %q, want the denial, not the stop reason", got)
	}
	if answer != "partial" {
		t.Fatalf("answer = %q, want the text the run has", answer)
	}
}

// A run with no answer gives the caller nothing to print; in practice the
// runner substitutes a canned sentence and marks the stop reason instead.
func TestRun_EmptyAnswerIsEmpty(t *testing.T) {
	store := newRunStore(t)
	job := addRunJob(t, store, "deny")
	session := &fakeSession{resp: turn.AgentResponse{}}

	answer, err := jobs.Run(context.Background(), session, approval.NewBroker(), store, job, jobs.RunOptions{})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if answer != "" {
		t.Fatalf("answer = %q, want nothing to print", answer)
	}
}
