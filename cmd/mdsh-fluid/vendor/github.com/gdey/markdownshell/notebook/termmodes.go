package notebook

import (
	"bytes"
	"strconv"
)

// termModes follows the terminal modes a live shell's programs set, as
// a terminal would, so a window that opens the pane anew, as when its
// tab moves to another window, can be put back in them: the alternate
// screen a full-screen program draws on, the keys it reads, the mouse
// reports it asks for.
type termModes struct {
	// dec holds the DEC private modes followed, set or reset, in the
	// order first seen.
	dec   map[int]bool
	order []int
	// keypad is set for the application keypad (ESC =).
	keypad bool
	// carry is an escape cut off at the end of the last write.
	carry []byte
}

// followed are the DEC private modes termModes puts a new window back
// in: cursor keys, wraparound, cursor blink and visibility, mouse
// reports, focus reports and bracketed paste. The alternate screen is
// followed too, and drawn for apart.
var followed = map[int]bool{1: true, 7: true, 12: true, 25: true, 1000: true, 1002: true, 1003: true, 1004: true, 1005: true, 1006: true, 1015: true, 2004: true, 47: true, 1047: true, 1049: true}

// altModes are the modes that switch to the alternate screen.
var altModes = []int{47, 1047, 1049}

// carryMax is the longest escape held over to the next write; longer
// ones aren't modes.
const carryMax = 64

// write follows the modes p sets.
func (m *termModes) write(p []byte) {
	if len(m.carry) > 0 {
		p = append(m.carry, p...)
		m.carry = nil
	}
	for {
		i := bytes.IndexByte(p, 0x1b)
		if i < 0 {
			return
		}
		p = p[i:]
		n, done := m.escape(p)
		if !done {
			if len(p) <= carryMax {
				m.carry = append([]byte(nil), p...)
			}
			return
		}
		p = p[n:]
	}
}

// escape follows the escape p starts with, and says how long it is,
// or that it is cut off.
func (m *termModes) escape(p []byte) (n int, done bool) {
	if len(p) < 2 {
		return 0, false
	}
	switch p[1] {
	case '=':
		m.keypad = true
		return 2, true
	case '>':
		m.keypad = false
		return 2, true
	case 'c':
		*m = termModes{}
		return 2, true
	case '[':
	default:
		return 1, true
	}
	if len(p) < 3 {
		return 0, false
	}
	if p[2] != '?' {
		return 2, true
	}
	j := 3
	for j < len(p) && (p[j] >= '0' && p[j] <= '9' || p[j] == ';') {
		j++
	}
	if j == len(p) {
		return 0, false
	}
	if p[j] != 'h' && p[j] != 'l' {
		return j, true
	}
	on := p[j] == 'h'
	for _, s := range bytes.Split(p[3:j], []byte{';'}) {
		mode, err := strconv.Atoi(string(s))
		if err != nil || !followed[mode] {
			continue
		}
		if m.dec == nil {
			m.dec = map[int]bool{}
		}
		if _, seen := m.dec[mode]; !seen {
			m.order = append(m.order, mode)
		}
		m.dec[mode] = on
	}
	return j + 1, true
}

// alt reports whether the alternate screen is on.
func (m *termModes) alt() bool {
	for _, mode := range altModes {
		if m.dec[mode] {
			return true
		}
	}
	return false
}

// restore is what puts a terminal just reset in the modes followed,
// but for the alternate screen.
func (m *termModes) restore() []byte {
	var b bytes.Buffer
	for _, mode := range m.order {
		if mode == 47 || mode == 1047 || mode == 1049 {
			continue
		}
		c := byte('l')
		if m.dec[mode] {
			c = 'h'
		}
		b.WriteString("\x1b[?" + strconv.Itoa(mode))
		b.WriteByte(c)
	}
	if m.keypad {
		b.WriteString("\x1b=")
	}
	return b.Bytes()
}

// redraw is what draws a shell's screen again on a terminal just reset,
// from screen, the end of what the shell showed: screen, then the
// modes it left on. On the alternate screen, when screen no longer
// holds the switch to it, what screen holds of it is only the last
// changes to a screen long drawn: the alternate screen is cleared, and
// fresh says the program on it should be had to draw it all again.
func (m *termModes) redraw(screen []byte) (out []byte, fresh bool) {
	if m.alt() && !hasAltSwitch(screen) {
		out = append(out, "\x1b[?1049h\x1b[H\x1b[2J"...)
		return append(out, m.restore()...), true
	}
	out = append(out, screen...)
	return append(out, m.restore()...), false
}

// hasAltSwitch reports whether screen switches to the alternate screen.
func hasAltSwitch(screen []byte) bool {
	for _, mode := range altModes {
		if bytes.Contains(screen, []byte("\x1b[?"+strconv.Itoa(mode)+"h")) {
			return true
		}
	}
	return false
}
