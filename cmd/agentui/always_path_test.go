package agentui

import (
	"testing"
	"time"

	"github.com/invokr-agent/invokr/capability/approval"
)

// "always" on a file covers that file, whatever its name looks like.
func TestAlwaysCoversOneFile(t *testing.T) {
	edit := func(paths ...string) approval.Request {
		subject := ""
		for _, path := range paths {
			subject += path + " "
		}
		return approval.Request{Tool: "edit", Subject: subject[:len(subject)-1], SubjectIsPathList: true, Paths: paths}
	}
	const big = "/home/u/My Big Project/x.go"
	for name, tc := range map[string]struct {
		req   approval.Request
		want  string
		other []approval.Request
	}{
		"blanks in the name": {edit(big), big, []approval.Request{edit("/home/u/My Big Other/y.go"), edit(big + " y"), edit(big, "b.go")}},
		"one blank":          {edit("My File.go"), "My File.go", []approval.Request{edit("My File.go x")}},
		"star in the name":   {edit("docs/a*.md"), "", nil},
		"several files":      {edit("a.txt", "b.txt"), "", nil},
		"several, blanks":    {edit(big, "/home/u/My Big Project/y.go"), "", nil},
		"cannot be stored":   {edit("docs/é.md"), "", nil},
		"path of an lsp call": {approval.Request{Tool: "edit", Subject: "My Big Project/x.go", Paths: []string{"My Big Project/x.go", "/r/My Big Project/x.go"}}, "My Big Project/x.go",
			[]approval.Request{{Tool: "edit", Subject: "My Big Other/y.go"}}},
		"star in a tool name": {approval.Request{Tool: "tools", Subject: "enable web_*", GrantPattern: "enable web_*"}, "", nil},
		"star in a command":   {approval.Request{Tool: "shell", Subject: "rm *.txt"}, "", nil},
	} {
		got, err := grantPattern(tc.req)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("%s: grantPattern = %q, %v; want %q", name, got, err, tc.want)
			continue
		}
		if err != nil {
			continue
		}
		store := approval.NewStore("")
		if _, err := store.Add(approval.Grant{Tool: "edit", ArgPattern: got, Scope: approval.ScopeGlobal, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if _, ok := store.Match(tc.req); !ok {
			t.Errorf("%s: %q does not cover the file it was made for", name, got)
		}
		for _, other := range tc.other {
			if _, ok := store.Match(other); ok {
				t.Errorf("%s: %q covers %q", name, got, other.Paths)
			}
		}
	}
}
