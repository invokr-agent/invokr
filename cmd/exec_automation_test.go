package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/runtime"
	"github.com/invokr-agent/invokr/platform/turn"
)

type cutShortExecSession struct {
	execFakeSession
	resp turn.AgentResponse
}

func (s *cutShortExecSession) Send(context.Context, string) (turn.AgentResponse, error) {
	return s.resp, nil
}

func TestExecReportsAnUnfinishedRunAfterItsAnswer(t *testing.T) {
	refused := []turn.ToolOutcome{{Tool: "shell", Kind: turn.OutcomeKindDenied}}
	for _, tc := range []struct {
		name       string
		resp       turn.AgentResponse
		unfinished bool
	}{
		{"finished", turn.AgentResponse{Message: "answer"}, false},
		{"cut short", turn.AgentResponse{Message: "answer", StopReason: "step_limit"}, true},
		{"refused keeps its code", turn.AgentResponse{Message: "answer", StopReason: "step_limit", ToolFailures: refused}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := &cutShortExecSession{execFakeSession{id: "s"}, tc.resp}
			services := runtime.Services{App: config.AppConfig{Memory: config.MemoryConfig{Dir: t.TempDir()}}.WithDefaults(), Events: events.NewOrderedDispatcher(nil), Approvals: approval.NewBroker(), Session: session}
			var out bytes.Buffer
			err := runExecPrompt(context.Background(), services, &out, &bytes.Buffer{}, "go", execOptions{})
			if errors.Is(err, turn.ErrUnfinished) != tc.unfinished || (err == nil) != (tc.name == "finished") {
				t.Fatalf("err = %v", err)
			}
			if out.String() != "answer\n" {
				t.Fatalf("stdout = %q, want the answer", out.String())
			}
		})
	}
}

func TestExecRefusesAnUnknownPermission(t *testing.T) {
	root := testRoot(t)
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"exec", "--allow", "read-olny", "hi"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), `unknown permission "read-olny"; use read-only, tests, write, network`) {
		t.Fatalf("err = %v", err)
	}
}

func TestToolsFlagIsMarkedForTheNameCheck(t *testing.T) {
	for _, args := range [][]string{{"--tools", "shell", "exec", "hi"}, {"exec", "--tools", "shell", "hi"}, {"exec", "hi"}} {
		var got runtime.Options
		root, _ := newRootCmd(config.AppConfig{}, func(_ config.AppConfig, opts runtime.Options) (commandRuntime, error) {
			got = opts
			return nil, errors.New("stop here")
		})
		root.SetOut(&bytes.Buffer{})
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(args)
		_ = root.Execute()
		if want := len(args) > 2; got.ToolsFlagSet != want {
			t.Errorf("%v: ToolsFlagSet = %v, want %v", args, got.ToolsFlagSet, want)
		}
	}
}

func TestExecShowsWhatWasSkippedOutsideTheAnswer(t *testing.T) {
	session := &cutShortExecSession{execFakeSession{id: "s"}, turn.AgentResponse{Message: "answer"}}
	services := runtime.Services{App: config.AppConfig{Memory: config.MemoryConfig{Dir: t.TempDir()}}.WithDefaults(), Events: events.NewOrderedDispatcher(nil), Approvals: approval.NewBroker(), Session: session, Skips: &events.Skips{}}
	services.Skips.Report(`skill "a"`, errors.New("no description"))
	var out, errOut bytes.Buffer
	if err := runExecPrompt(context.Background(), services, &out, &errOut, "go", execOptions{}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "answer\n" || strings.Count(errOut.String(), `skipped skill "a": no description`) != 1 {
		t.Fatalf("stdout = %q, stderr = %q", out.String(), errOut.String())
	}
}
