package termstatus

import (
	"bytes"
	"io"
)

// Stripper is a pipe's end of a program's stream: it passes what is
// written to it on to w with the OSC 7501 reports taken out, since a
// pipe shows them as noise, and reports each one that parses to Report,
// however it is split across writes. The feature query is dropped
// without an answer, as a pipe gives none. Other escape sequences pass
// unchanged.
type Stripper struct {
	w      io.Writer
	Report func(Report)
	// held is the start of a sequence whose end hasn't come yet.
	held []byte
}

// NewStripper passes what is written to it on to w without the OSC
// 7501 reports in it, which go to report, which may be nil.
func NewStripper(w io.Writer, report func(Report)) *Stripper {
	return &Stripper{w: w, Report: report}
}

var oscStart = []byte("\x1b]")

// Write passes p on, less its reports.
func (s *Stripper) Write(p []byte) (int, error) {
	buf := p
	if len(s.held) > 0 {
		buf = append(s.held, p...)
		s.held = nil
	}
	var out []byte
	for len(buf) > 0 {
		i := bytes.Index(buf, oscStart)
		if i < 0 {
			// A lone ESC at the end may start one.
			if buf[len(buf)-1] == 0x1b {
				out = append(out, buf[:len(buf)-1]...)
				s.held = []byte{0x1b}
			} else {
				out = append(out, buf...)
			}
			break
		}
		out = append(out, buf[:i]...)
		buf = buf[i:]
		end, term := oscEnd(buf)
		if end < 0 {
			if len(buf) > MaxSequence+2 {
				// Too long for a report: not one.
				out = append(out, buf[:2]...)
				buf = buf[2:]
				continue
			}
			s.held = append([]byte(nil), buf...)
			break
		}
		seq := buf[:end]
		if term > 0 && bytes.HasPrefix(seq, oscPrefix) {
			if body := string(seq[len(oscPrefix):]); !IsQuery(body) {
				if r, ok := Parse(body); ok && s.Report != nil {
					s.Report(r)
				}
			}
		} else {
			out = append(out, buf[:end+term]...)
		}
		buf = buf[end+term:]
	}
	if len(out) > 0 && s.w != nil {
		if _, err := s.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// oscEnd finds the end of the OSC sequence buf starts with: the index
// of its terminator and the terminator's length, 1 for BEL and 2 for
// ESC \. An ESC followed by anything else ends it as noise, with no
// terminator, and such a sequence is no report. -1 when the end hasn't
// come.
func oscEnd(buf []byte) (end, term int) {
	for i := 2; i < len(buf); i++ {
		switch buf[i] {
		case 0x07:
			return i, 1
		case 0x1b:
			if i+1 >= len(buf) {
				return -1, 0
			}
			if buf[i+1] == '\\' {
				return i, 2
			}
			return i, 0
		}
	}
	return -1, 0
}

// Strip is p without the OSC 7501 reports in it, for output kept whole,
// such as a background block's.
func Strip(p []byte) []byte {
	if !bytes.Contains(p, oscPrefix) {
		return p
	}
	var out bytes.Buffer
	s := NewStripper(&out, nil)
	s.Write(p)
	out.Write(s.held)
	return out.Bytes()
}
