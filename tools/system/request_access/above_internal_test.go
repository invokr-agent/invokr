package request_access

import (
	"path/filepath"
	"testing"
)

func TestRefusesAPathAboveTheInvokrHome(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("INVOKR_HOME", filepath.Join(parent, "a", "state"))
	if err := refused(filepath.Join(parent, "a")); err == nil {
		t.Fatal("accepted a parent of the Invokr home")
	}
	if err := refused(filepath.Join(parent, "b")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(parent, "c", "user"))
	if err := refused(filepath.Join(parent, "c")); err == nil {
		t.Fatal("accepted a parent of the home directory")
	}
}
