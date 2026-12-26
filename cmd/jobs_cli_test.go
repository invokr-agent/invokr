package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
	"github.com/spf13/cobra"
)

func TestConfirmPurgeAcceptsInputWithoutNewline(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetIn(strings.NewReader("yes"))
	cmd.SetOut(&bytes.Buffer{})

	if !confirm(cmd, "This will remove all jobs.") {
		t.Fatal("confirm rejected yes at EOF")
	}
}

func TestJobsAddRefusesAnUnknownPermission(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // never the real crontab
	app := config.AppConfig{Memory: config.MemoryConfig{Dir: t.TempDir()}, Toolbox: config.ToolboxConfig{Dir: t.TempDir()}}
	cmd := NewJobsCmd(&app)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"add", "nightly", "--schedule", "0 3 * * *", "--prompt", "x", "--allow", "wirte"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), `unknown permission "wirte"`) {
		t.Fatalf("err = %v", err)
	}
}
