package jobs

import (
	"context"
	"fmt"
	"io"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/platform/turn"
	"go.uber.org/zap"
)

type RunOptions struct {
	// FailOnToolError records an error status and returns an error when the
	// run completed but had tool failures.
	FailOnToolError bool
	// Logger reports RecordRun bookkeeping failures; nil silences them.
	Logger *zap.Logger
	// Answer receives the model's answer; nil drops it.
	Answer io.Writer
	// ToolTiers are the tiers installed toolbox tools raise, on top of the
	// built-in ones a stored policy may name.
	ToolTiers []string
}

// Run executes job's prompt on the caller-supplied session, auto-deciding
// approval requests from broker per the job's approval policy, and records the
// run status in store. The session is injected by the caller so this package
// stays free of runtime dependencies (platform/runtime imports jobs, not the
// other way around).
func Run(ctx context.Context, session turn.Session, broker *approval.Broker, store *Store, job Job, opts RunOptions) error {
	if err := approval.CheckPolicy(job.ApprovalPolicy, opts.ToolTiers); err != nil {
		RecordStatus(store, job.ID, "error: "+err.Error(), opts.Logger)
		return fmt.Errorf("jobs: %s: %w", job.Name, err)
	}
	stop := drainApprovals(broker, approval.ParsePolicy(job.ApprovalPolicy))
	defer stop()

	resp, err := session.Send(ctx, job.Prompt)
	if err != nil {
		RecordStatus(store, job.ID, "error: "+err.Error(), opts.Logger)
		return err
	}
	if opts.Answer != nil {
		_, _ = fmt.Fprintln(opts.Answer, resp.Message)
	}
	for _, failure := range resp.ToolFailures {
		if failure.Kind == turn.OutcomeKindDenied {
			status := fmt.Sprintf("denied: %s: %s", failure.Tool, failure.Detail)
			RecordStatus(store, job.ID, status, opts.Logger)
			return fmt.Errorf("jobs: %s: %s", job.Name, status)
		}
	}
	if opts.FailOnToolError && len(resp.ToolFailures) > 0 {
		status := fmt.Sprintf("error: %d tool failure(s)", len(resp.ToolFailures))
		RecordStatus(store, job.ID, status, opts.Logger)
		return fmt.Errorf("jobs: %s: %s", job.Name, status)
	}
	if err := resp.Unfinished(); err != nil {
		RecordStatus(store, job.ID, "error: "+err.Error(), opts.Logger)
		return fmt.Errorf("jobs: %s: %w", job.Name, err)
	}
	RecordStatus(store, job.ID, "ok", opts.Logger)
	return nil
}

// RecordStatus persists a run status for jobID, truncating it to 255 runes.
// It uses a background context so a cancelled run still gets its status
// recorded; RecordRun failures are logged on logger when non-nil.
func RecordStatus(store *Store, jobID, status string, logger *zap.Logger) {
	if runes := []rune(status); len(runes) > 255 {
		status = string(runes[:255])
	}
	if err := store.RecordRun(context.Background(), jobID, status); err != nil && logger != nil {
		logger.Warn("record run failed", zap.Error(err))
	}
}

func drainApprovals(broker *approval.Broker, policy approval.TierPolicy) func() {
	return approval.Drain(broker, func(req approval.Request) approval.Decision {
		if policy.Approves(req) {
			return approval.Decision{Approved: true, Reason: "job policy allow"}
		}
		return approval.Decision{Reason: "job policy deny"}
	})
}
