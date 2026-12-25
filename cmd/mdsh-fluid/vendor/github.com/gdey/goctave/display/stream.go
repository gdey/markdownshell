package display

import (
	"errors"
	"io"
)

// cellSrc formats element i (column-major) of an array on demand.
type cellSrc func(i int) string

// ticker is polled inside long formatting loops; tick reports whether the
// work must stop. A nil *outBuf never stops.
type ticker interface{ tick() bool }

// ErrTooDeep is returned by Display and Disp for a value whose containers
// are nested more than MaxNesting deep.
var ErrTooDeep = errors.New("display: value is nested too deeply to be displayed")

// MaxNesting is the deepest nesting of cells and structs Display and Disp
// print; deeper values end the output with ErrTooDeep.
const MaxNesting = 512

// flushAt is the size at which buffered text is handed to the writer.
const flushAt = 32 << 10

// outBuf is the streaming output buffer of a printer. It has the writing
// methods of strings.Builder; once the destination reports an error (or
// the Poll callback asks to stop) it drops everything written to it.
type outBuf struct {
	w    io.Writer
	buf  []byte
	err  error
	poll func() error
	ops  int
}

func (b *outBuf) stopped() bool { return b.err != nil }

// tick polls for cancellation; it reports whether formatting must stop.
func (b *outBuf) tick() bool {
	if b == nil {
		return false
	}
	if b.err == nil && b.poll != nil {
		b.err = b.poll()
	}
	return b.err != nil
}

func (b *outBuf) flush() {
	if b.err != nil || len(b.buf) == 0 {
		b.buf = b.buf[:0]
		return
	}
	_, b.err = b.w.Write(b.buf)
	b.buf = b.buf[:0]
	if b.err == nil && b.poll != nil {
		b.err = b.poll()
	}
}

func (b *outBuf) finish() error {
	b.flush()
	return b.err
}

// WriteString appends s to the output.
func (b *outBuf) WriteString(s string) (int, error) {
	if b.err != nil {
		return len(s), nil
	}
	b.buf = append(b.buf, s...)
	if len(b.buf) >= flushAt {
		b.flush()
	}
	return len(s), nil
}

// Write appends p to the output.
func (b *outBuf) Write(p []byte) (int, error) {
	if b.err != nil {
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	if len(b.buf) >= flushAt {
		b.flush()
	}
	return len(p), nil
}

// WriteByte appends c to the output.
func (b *outBuf) WriteByte(c byte) error {
	if b.err == nil {
		b.buf = append(b.buf, c)
	}
	return nil
}

func newPrinter(w io.Writer, o Options) *printer {
	p := &printer{o: o}
	p.sb.w = w
	p.sb.poll = o.Poll
	return p
}

// enter accounts for one more value being printed; it reports false when
// the output has stopped or the value is nested too deeply.
func (p *printer) enter() bool {
	if p.sb.err != nil {
		return false
	}
	p.sb.ops++
	if p.sb.ops&0xff == 0 && p.sb.tick() {
		return false
	}
	if p.level >= MaxNesting {
		p.sb.flush()
		if p.sb.err == nil {
			p.sb.err = ErrTooDeep
		}
		return false
	}
	p.level++
	return true
}

func (p *printer) leave() { p.level-- }
