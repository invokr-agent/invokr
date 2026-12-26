package events

import (
	"slices"
	"sync"

	"github.com/invokr-agent/invokr/support/strutil"
)

// Skips collects what start-up left out (MCP servers, tools, skills, agents)
// until a screen can show it, and tells each once per process. The nil value
// drops everything.
type Skips struct {
	mu            sync.Mutex
	seen, pending []string
	show          func(string)
}

// Report tells that what was skipped, and why.
func (s *Skips) Report(what string, why error) {
	if s == nil {
		return
	}
	text := "skipped " + what + ": " + strutil.OneLine(why.Error())
	s.mu.Lock()
	if slices.Contains(s.seen, text) {
		s.mu.Unlock()
		return
	}
	s.seen = append(s.seen, text)
	show := s.show
	if show == nil {
		s.pending = append(s.pending, text)
	}
	s.mu.Unlock()
	if show != nil {
		show(text)
	}
}

// Attach sends the waiting reports and all later ones to show; nil makes later
// ones wait again.
func (s *Skips) Attach(show func(string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	var waiting []string
	if s.show = show; show != nil {
		waiting, s.pending = s.pending, nil
	}
	s.mu.Unlock()
	for _, text := range waiting {
		show(text)
	}
}
