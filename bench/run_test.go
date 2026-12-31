package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeBin writes a script that prints one ledger line and exits with the given
// code, standing in for the invokr binary execRun drives.
func fakeBin(t *testing.T, code int) string {
	path := filepath.Join(t.TempDir(), "invokr")
	script := fmt.Sprintf("#!/bin/sh\nprintf '{\"type\":\"thread.completed\",\"message\":\"partial work\"}\\n'\nexit %d\n", code)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func fakeOptions(t *testing.T, code int) options {
	return options{bin: fakeBin(t, code), baseURL: "http://127.0.0.1:9", model: "fake", timeout: time.Minute}
}

// A run cut short by a budget ends with 3 but still wrote its ledger, and the
// task's check.sh decides whether the work counts: the harness result has to
// come from that check, not from the exit code.
func TestExecRunScoresAnUnfinishedRun(t *testing.T) {
	events, final, err := execRun(fakeOptions(t, 3), t.TempDir(), t.TempDir(), "go")
	if err != nil {
		t.Fatalf("exit 3 must stay scoreable: %v", err)
	}
	if len(events) != 1 || final != "partial work" {
		t.Fatalf("events = %#v, final = %q, want the ledger parsed", events, final)
	}
}

// Every other non-zero code is a run that went wrong, so the task scores as
// an error rather than as an unfinished attempt.
func TestExecRunStillFailsOnOtherCodes(t *testing.T) {
	_, _, err := execRun(fakeOptions(t, 1), t.TempDir(), t.TempDir(), "go")
	if err == nil {
		t.Fatal("exit 1 must still be an error")
	}
}
