package agentui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/invokr-agent/invokr/platform/turn"
	inference "github.com/rivt-ai/go-inference-router"
)

type imageSession struct {
	fakeSession
	images []inference.ContentBlock
}

func (s *imageSession) SendImages(_ context.Context, text string, images []inference.ContentBlock) (turn.AgentResponse, error) {
	s.calls, s.images = append(s.calls, text), images
	return turn.AgentResponse{Message: "a cat"}, nil
}

func TestPastedImagePath(t *testing.T) {
	dir := t.TempDir()
	png := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(png, []byte{1}, 0o600); err != nil {
		t.Fatal(err)
	}
	for paste, want := range map[string]string{
		png:                          png,
		"'" + png + "'\n":            png,
		"file://" + png:              png,
		filepath.Join(dir, "no.png"): "",
		filepath.Join(dir, "a.txt"):  "",
		"look at this " + png:        "",
	} {
		if got := pastedImagePath(paste); got != want {
			t.Errorf("pastedImagePath(%q) = %q, want %q", paste, got, want)
		}
	}
}

// A dropped image path becomes an [image N] marker, and the image rides on the
// next submit through SendImages rather than as pasted text.
func TestPastedImageIsSentWithPrompt(t *testing.T) {
	png := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(png, []byte{1, 2}, 0o600); err != nil {
		t.Fatal(err)
	}
	session := &imageSession{}
	m := newModel(context.Background(), session, nil, nil, fakeLogSource{}, false, nil, nil)
	m.width, m.height = 120, 24

	_, cmd := m.Update(tea.PasteMsg{Content: png})
	if cmd == nil {
		t.Fatal("image path paste produced no command")
	}
	m.Update(cmd())
	m.input.InsertString("what is this?")
	if got := m.input.Value(); got != "[image 1: shot.png, 2 B] what is this?" {
		t.Fatalf("input = %q, want the image marker", got)
	}
	_, cmd = m.submit()
	cmd().(tea.BatchMsg)[0]() // the send
	if len(session.images) != 1 || string(session.images[0].Media.Data) != "\x01\x02" || len(m.images) != 0 {
		t.Fatalf("sent images = %#v, pending = %d; want the pasted image sent once", session.images, len(m.images))
	}
}

func TestTabOnAnImageSuggestionAttachesIt(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shot.png", []byte{1, 2}, 0o600); err != nil {
		t.Fatal(err)
	}
	m := newModel(context.Background(), &imageSession{}, nil, nil, fakeLogSource{}, false, nil, nil)
	m.input.SetValue("see @shot")
	m.completion = completion{items: []string{"@shot.png"}, token: "@shot"}
	cmd := m.attachCompletedImage(tea.KeyPressMsg{Code: tea.KeyTab})
	if cmd == nil {
		t.Fatal("tab did not attach the image")
	}
	m.Update(cmd())
	if got := m.input.Value(); got != "see [image 1: shot.png, 2 B] " || len(m.images) != 1 {
		t.Fatalf("input = %q with %d images", got, len(m.images))
	}
}

// An image is sent only with a prompt that still has its marker.
func TestOnlyImagesNamedInThePromptAreSent(t *testing.T) {
	for text, want := range map[string]int{"plain": 0, "[image 2: b.png, 1 B] this": 1, "[image 1: a.png, 1 B] [image 2: b.png, 1 B]": 2} {
		session := &imageSession{}
		m := newModel(context.Background(), session, nil, nil, fakeLogSource{}, false, nil, nil)
		for _, name := range []string{"a.png", "b.png"} {
			m.Update(imagePastedMsg{name: name, image: inference.ImageData("image/png", []byte(name[:1]))})
		}
		m.input.SetValue(text)
		_, cmd := m.submit()
		cmd().(tea.BatchMsg)[0]() // the send
		if len(session.images) != want || want == 1 && string(session.images[0].Media.Data) != "b" || len(m.images) != 0 {
			t.Errorf("%q sent %d images, want %d; %d kept", text, len(session.images), want, len(m.images))
		}
	}
}

type steeredImageSession struct {
	imageSession
	steered []string
}

func (s *steeredImageSession) Steer(text string)       { s.steered = append(s.steered, text) }
func (s *steeredImageSession) Unsteer() (string, bool) { return "", false }
func (s *steeredImageSession) DropSteered()            {}

// A prompt with an image does not join the running turn, which takes text only:
// it is sent with its image when the turn ends.
func TestQueuedImageIsSentAfterTheTurn(t *testing.T) {
	session := &steeredImageSession{}
	m := newModel(context.Background(), session, nil, nil, fakeLogSource{}, false, nil, nil)
	m.sending = true
	queue := func(text string) {
		m.input.InsertString(text)
		m.submit() //nolint:errcheck
	}
	queue("first")
	m.Update(imagePastedMsg{name: "a.png", image: inference.ImageData("image/png", []byte("a"))})
	queue("look")
	queue("third")
	if len(session.steered) != 1 || session.steered[0] != "first" {
		t.Fatalf("joined the turn: %q", session.steered)
	}
	m.queued = m.queued[1:] // the turn took the first
	m.sending = false
	cmd := m.flushQueued(false, nil)
	cmd().(tea.BatchMsg)[0]() // the send
	if len(session.images) != 1 || len(m.queued) != 1 {
		t.Fatalf("sent %d images, %q still queued", len(session.images), m.queued)
	}
}
