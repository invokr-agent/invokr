package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/capability/jobs"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"

	"go.uber.org/zap"
)

type noticeRecorder struct {
	mu      sync.Mutex
	notices []string
}

func (n *noticeRecorder) Dispatch(_ context.Context, event events.Event) {
	if event.Notice == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notices = append(n.notices, event.Notice.Text)
}

func (n *noticeRecorder) all() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.notices...)
}

// newJobCommandService builds a CommandService wired only with what runJob
// touches: the jobs DB location, the session factory, and the notice sink.
func newJobCommandService(memDir string, newSession ChatSessionFunc) (*CommandService, *noticeRecorder) {
	rec := &noticeRecorder{}
	return &CommandService{
		app:        config.AppConfig{Memory: config.MemoryConfig{Dir: memDir}},
		newSession: newSession,
		events:     rec,
		running:    map[string]struct{}{},
		logger:     zap.NewNop(),
	}, rec
}

func addStoredJob(t *testing.T, memDir string) jobs.Job {
	t.Helper()
	db, store, err := jobs.OpenStore(config.AppConfig{Memory: config.MemoryConfig{Dir: memDir}})
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer func() { _ = db.Close() }()
	job, err := store.Add(context.Background(), "slash-job", "* * * * *", "do it", "deny")
	if err != nil {
		t.Fatalf("store.Add: %v", err)
	}
	return job
}

func storedStatus(t *testing.T, memDir, id string) *string {
	t.Helper()
	db, store, err := jobs.OpenStore(config.AppConfig{Memory: config.MemoryConfig{Dir: memDir}})
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer func() { _ = db.Close() }()
	job, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	return job.LastStatus
}

// The store is opened before the session is created, so a job whose DB cannot
// be opened never runs — and the failure is still reported as a notice.
func TestRunJobStoreOpenFailureSkipsRun(t *testing.T) {
	// A memory dir that is really a regular file cannot host the sqlite DB.
	memDir := filepath.Join(t.TempDir(), "memory-dir")
	if err := os.WriteFile(memDir, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	var called bool
	c, rec := newJobCommandService(memDir, func(string) (turn.IdentifiedSession, *approval.Broker, error) {
		called = true
		return nil, nil, nil
	})
	c.running["blocked"] = struct{}{}

	c.runJob(jobs.Job{ID: "missing", Name: "blocked", ApprovalPolicy: "deny"})

	if called {
		t.Fatal("session factory was called even though the store could not be opened")
	}
	if _, active := c.running["blocked"]; active {
		t.Fatal("runJob did not release its running-job slot")
	}
	notices := rec.all()
	if len(notices) != 1 || !strings.Contains(notices[0], "job blocked completed: error: ") {
		t.Fatalf("notices = %v, want one store-open error notice", notices)
	}
}

// A session-creation failure records the error status on the job and reports it.
func TestRunJobSessionFailureRecordsStatus(t *testing.T) {
	memDir := t.TempDir()
	job := addStoredJob(t, memDir)
	c, rec := newJobCommandService(memDir, func(string) (turn.IdentifiedSession, *approval.Broker, error) {
		return nil, nil, errors.New("no session for you")
	})
	c.running[job.Name] = struct{}{}

	c.runJob(job)

	status := storedStatus(t, memDir, job.ID)
	if status == nil || *status != "error: no session for you" {
		t.Fatalf("LastStatus = %v, want %q", status, "error: no session for you")
	}
	notices := rec.all()
	if len(notices) != 1 || !strings.Contains(notices[0], "no session for you") {
		t.Fatalf("notices = %v, want one session-failure notice", notices)
	}
	if _, active := c.running[job.Name]; active {
		t.Fatal("runJob did not release its running-job slot")
	}
}

// The TUI notice is the only place a scheduled run's answer survives in a live
// session, so it goes under the completion line rather than replacing it.
func TestRunJobNoticeCarriesTheAnswer(t *testing.T) {
	memDir := t.TempDir()
	job := addStoredJob(t, memDir)
	c, rec := newJobCommandService(memDir, func(string) (turn.IdentifiedSession, *approval.Broker, error) {
		return &answerSession{}, nil, nil
	})
	c.running[job.Name] = struct{}{}

	c.runJob(job)

	want := "job " + job.Name + " completed: ok\nthree open issues"
	notices := rec.all()
	if len(notices) != 1 || notices[0] != want {
		t.Fatalf("notices = %v, want %q", notices, want)
	}
	if got := storedStatus(t, memDir, job.ID); got == nil || *got != "ok" {
		t.Fatalf("LastStatus = %v, want ok", got)
	}
}

type answerSession struct{}

func (answerSession) SessionID() string { return "job-chat" }

func (answerSession) Send(context.Context, string) (turn.AgentResponse, error) {
	return turn.AgentResponse{Message: "three open issues"}, nil
}

// cutOffSession answers, then the run is scored unfinished: the notice must
// still show the answer under a status that is not "ok".
type cutOffSession struct{}

func (cutOffSession) SessionID() string { return "job-chat" }

func (cutOffSession) Send(context.Context, string) (turn.AgentResponse, error) {
	return turn.AgentResponse{Message: "two of five files triaged", StopReason: "step_limit"}, nil
}

// A run cut off by a budget limit reports "error: run not finished: <reason>",
// and the answer it managed still sits under that line rather than vanishing.
func TestRunJobNoticeCarriesAnswerUnderNonOKStatus(t *testing.T) {
	memDir := t.TempDir()
	job := addStoredJob(t, memDir)
	c, rec := newJobCommandService(memDir, func(string) (turn.IdentifiedSession, *approval.Broker, error) {
		return &cutOffSession{}, nil, nil
	})
	c.running[job.Name] = struct{}{}

	c.runJob(job)

	notices := rec.all()
	if len(notices) != 1 {
		t.Fatalf("notices = %v, want one notice", notices)
	}
	want := "job " + job.Name + " completed: error: jobs: " + job.Name + ": run not finished: step_limit\ntwo of five files triaged"
	if notices[0] != want {
		t.Fatalf("notices = %q, want %q", notices[0], want)
	}
}
