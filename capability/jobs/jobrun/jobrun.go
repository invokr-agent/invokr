// Package jobrun executes scheduled jobs via a fresh runtime bootstrap. Split
// from internal/jobs because internal/runtime imports tools/system, which
// needs to import internal/jobs (schedule tool) without a cycle.
package jobrun

import (
	"context"
	"fmt"

	"github.com/invokr-agent/invokr/capability/jobs"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/runtime"
	"github.com/invokr-agent/invokr/tools/system/toolbox"
)

// RunJob executes a scheduled job using a fresh runtime bootstrap. The run
// itself (approval drain, send, status recording) is jobs.Run; this wrapper
// only supplies the session.
func RunJob(ctx context.Context, app config.AppConfig, store *jobs.Store, job jobs.Job, opts jobs.RunOptions) error {
	rt, err := runtime.Bootstrap(app, runtime.Options{})
	if err != nil {
		jobs.RecordStatus(store, job.ID, "error: bootstrap: "+err.Error(), opts.Logger)
		return fmt.Errorf("jobs: bootstrap %s: %w", job.Name, err)
	}
	// Teardown order is now stop-drain (inside jobs.Run) then rt.Cleanup(),
	// the reverse of the previous single deferred block. Safe: runtime
	// cleanup issues no approval requests, so nothing can block on the
	// already-stopped drain goroutine.
	defer func() { _ = rt.Cleanup() }()

	s := rt.Services()
	opts.ToolTiers = toolbox.DeclaredTiers(s.App.Toolbox)
	return jobs.Run(ctx, s.Session, s.Approvals, store, job, opts)
}
