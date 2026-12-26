package agent

import (
	"strings"
)

const thinkOpen, thinkClose = "<think>", "</think>"

type thinkState int

const (
	beforeThink thinkState = iota
	inThink
	afterThink
	inAnswer
)

// thinkSplitter sorts streamed answer text whose server leaves a <think> block
// in it. Only a block at the very start counts: later the tags are something
// the answer talks about.
type thinkSplitter struct {
	think, answer func(string)
	pending       string
	state         thinkState
}

func (s *thinkSplitter) emit(delta string) {
	s.pending += delta
	if s.state == beforeThink {
		trimmed := strings.TrimLeft(s.pending, " \t\r\n")
		if len(trimmed) < len(thinkOpen) && strings.HasPrefix(thinkOpen, trimmed) {
			return
		}
		s.state = inAnswer
		if rest, ok := strings.CutPrefix(trimmed, thinkOpen); ok {
			s.pending, s.state = rest, inThink
		}
	}
	if s.state == inThink {
		text, rest, closed := strings.Cut(s.pending, thinkClose)
		if !closed {
			keep := partialSuffixLen(s.pending, thinkClose)
			text, rest = s.pending[:len(s.pending)-keep], s.pending[len(s.pending)-keep:]
		} else {
			s.state = afterThink
		}
		send(s.think, text)
		s.pending = rest
	}
	if s.state == afterThink {
		if s.pending = strings.TrimLeft(s.pending, " \t\r\n"); s.pending != "" {
			s.state = inAnswer
		}
	}
	if s.state == inAnswer {
		send(s.answer, s.pending)
		s.pending = ""
	}
}

// close releases what was held back as a possible part of a tag.
func (s *thinkSplitter) close() {
	if s.state == inThink {
		send(s.think, s.pending)
	} else {
		send(s.answer, s.pending)
	}
	s.pending = ""
}

func send(to func(string), text string) {
	if text != "" {
		to(text)
	}
}

// splitThinking moves a leading <think> block from the answer to the
// reasoning. A block that never closes is all reasoning.
func splitThinking(output completionOutput) completionOutput {
	if !strings.HasPrefix(strings.TrimLeft(output.content, " \t\r\n"), thinkOpen) {
		return output
	}
	var think, answer strings.Builder
	s := thinkSplitter{think: func(t string) { think.WriteString(t) }, answer: func(t string) { answer.WriteString(t) }}
	s.emit(output.content)
	s.close()
	output.content = answer.String()
	output.reasoning = appendReasoning(output.reasoning, strings.TrimSpace(think.String()))
	return output
}
