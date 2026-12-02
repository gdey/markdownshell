package notebook

import (
	"strings"
	"testing"
)

func TestTermModes(t *testing.T) {
	var m termModes
	// nvim's start, cut across writes mid-escape.
	for _, p := range []string{"$ nvim\r\n\x1b[?10", "49h\x1b[?1h\x1b", "=\x1b[?2004h\x1b[?1000;1006h\x1b[?25l", "hi\x1b[22;0;0t"} {
		m.write([]byte(p))
	}
	if !m.alt() {
		t.Fatal("not on the alternate screen")
	}
	if got, want := string(m.restore()), "\x1b[?1h\x1b[?2004h\x1b[?1000h\x1b[?1006h\x1b[?25l\x1b="; got != want {
		t.Errorf("restore: %q, want %q", got, want)
	}

	// The screen kept still holds the switch: it is drawn as it was.
	screen := []byte("$ nvim\r\n\x1b[?1049hhi")
	out, fresh := m.redraw(screen)
	if fresh || !strings.HasPrefix(string(out), string(screen)) || !strings.HasSuffix(string(out), "\x1b=") {
		t.Errorf("redraw: %q, %v", out, fresh)
	}
	// It doesn't: the alternate screen, cleared, for the program to
	// draw again.
	out, fresh = m.redraw([]byte("\x1b[5;1Hpartial"))
	if !fresh || strings.Contains(string(out), "partial") || !strings.HasPrefix(string(out), "\x1b[?1049h") {
		t.Errorf("redraw cut: %q, %v", out, fresh)
	}

	// The program ends.
	m.write([]byte("\x1b[?1049l\x1b[?1l\x1b>\x1b[?25h$ "))
	if m.alt() {
		t.Error("still on the alternate screen")
	}
	out, fresh = m.redraw([]byte("x\x1b[?1049ly"))
	if fresh || !strings.HasPrefix(string(out), "x\x1b[?1049ly") {
		t.Errorf("redraw after: %q, %v", out, fresh)
	}
	// A reset forgets them all.
	m.write([]byte("\x1bc"))
	if len(m.restore()) != 0 || m.alt() {
		t.Errorf("after reset: %q", m.restore())
	}
	// Other escapes, and a stray ESC, are passed over.
	m.write([]byte("\x1b[31mred\x1b[0m\x1b]0;title\x07\x1b[?25"))
	m.write([]byte("l"))
	if got := string(m.restore()); got != "\x1b[?25l" {
		t.Errorf("restore: %q", got)
	}
}
