package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/capability/jobs"
	"github.com/invokr-agent/invokr/config"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

func TestConfirmPurgeAcceptsInputWithoutNewline(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetIn(strings.NewReader("yes"))
	cmd.SetOut(&bytes.Buffer{})

	if !confirm(cmd, "This will remove all jobs.") {
		t.Fatal("confirm rejected yes at EOF")
	}
}

// errWriter fails every write, standing in for a closed pipe (cron's mailer
// gone, head of a pipe exited).
type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

// runJobsRunCmd drives the real `jobs run` command against a stubbed run and
// returns its stdout.
func runJobsRunCmd(t *testing.T, out *bytes.Buffer, answer string, runErr error) error {
	t.Helper()
	memDir := t.TempDir()
	app := config.AppConfig{Memory: config.MemoryConfig{Dir: memDir}}.WithDefaults()
	db, store, err := jobs.OpenStore(app)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	job, err := store.Add(context.Background(), "nightly", "0 3 * * *", "triage", "deny")
	_ = db.Close()
	if err != nil {
		t.Fatalf("store.Add: %v", err)
	}

	orig := runJobFn
	t.Cleanup(func() { runJobFn = orig })
	var gotJob jobs.Job
	runJobFn = func(_ context.Context, _ config.AppConfig, _ *jobs.Store, j jobs.Job, _ *zap.Logger, _ bool) (string, error) {
		gotJob = j
		return answer, runErr
	}

	cmd := newJobsRunCmd(&app)
	cmd.SetOut(out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SilenceUsage = true
	cmd.SetContext(context.Background())
	cmd.SetArgs([]string{job.Name})
	if err := cmd.Execute(); err != nil {
		return err
	}
	if gotJob.ID != job.ID {
		t.Fatalf("run got job %q, want %q", gotJob.ID, job.ID)
	}
	return nil
}

// The answer reaches stdout for a finished run, so cron mails what the job
// said; removing the print in newJobsRunCmd must fail this.
func TestJobsRunPrintsAnswerForFinishedRun(t *testing.T) {
	var out bytes.Buffer
	if err := runJobsRunCmd(t, &out, "three open issues", nil); err != nil {
		t.Fatalf("jobs run: %v", err)
	}
	if strings.TrimSpace(out.String()) != "three open issues" {
		t.Fatalf("stdout = %q, want the run's answer", out.String())
	}
}

// A cut-off run still prints its answer before the error goes to stderr.
func TestJobsRunPrintsAnswerForCutOffRun(t *testing.T) {
	var out bytes.Buffer
	runErr := errors.New("jobs: nightly: run not finished: step_limit")
	if err := runJobsRunCmd(t, &out, "partial answer", runErr); !errors.Is(err, runErr) {
		t.Fatalf("jobs run err = %v, want the run's error", err)
	}
	if strings.TrimSpace(out.String()) != "partial answer" {
		t.Fatalf("stdout = %q, want the cut-off run's answer", out.String())
	}
}

// A stdout that cannot be written is the command's error, like exec's, next to
// the run's own.
func TestJobsRunReturnsStdoutWriteError(t *testing.T) {
	wantErr, runErr := errors.New("stdout closed"), errors.New("run not finished")
	orig := runJobFn
	t.Cleanup(func() { runJobFn = orig })
	runJobFn = func(context.Context, config.AppConfig, *jobs.Store, jobs.Job, *zap.Logger, bool) (string, error) {
		return "an answer", runErr
	}

	memDir := t.TempDir()
	app := config.AppConfig{Memory: config.MemoryConfig{Dir: memDir}}.WithDefaults()
	db, store, err := jobs.OpenStore(app)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	job, err := store.Add(context.Background(), "nightly", "0 3 * * *", "triage", "deny")
	_ = db.Close()
	if err != nil {
		t.Fatalf("store.Add: %v", err)
	}

	cmd := newJobsRunCmd(&app)
	cmd.SetOut(errWriter{wantErr})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SilenceUsage = true
	cmd.SetContext(context.Background())
	cmd.SetArgs([]string{job.Name})
	if err := cmd.Execute(); !errors.Is(err, wantErr) || !errors.Is(err, runErr) {
		t.Fatalf("jobs run err = %v, want the stdout write error and the run's", err)
	}
}
