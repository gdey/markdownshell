package plugin

import (
	"os"
	"slices"
	"time"
)

// Running is a plugin's process, as the Console's Processes tab lists it
// apart from the shells' processes: a render going on, or a run plugin's
// process, which lives as long as its workspace.
type Running struct {
	PID    int    `json:"pid"`
	Plugin string `json:"plugin"`
	Lang   string `json:"lang"`
	// Block is the block's id, or "at line N": the fence it draws, or
	// the block it runs. A run plugin's process between blocks has none.
	Block string `json:"block"`
	// Secs is how long it has run, in seconds: a run plugin's process,
	// how long it has lived.
	Secs int `json:"secs"`
	// Runs marks a run plugin's process, and Idle one running no block.
	// BlockSecs is how long its block has run.
	Runs      bool `json:"runs,omitempty"`
	Idle      bool `json:"idle,omitempty"`
	BlockSecs int  `json:"blockSecs,omitempty"`
}

// running is a render's process, kept from when it starts until it
// ends.
type running struct {
	// host is the Host that started it: each file's, in mdsh-gui.
	host   *Host
	r      Running
	start  time.Time
	proc   *os.Process
	killed bool
	// blockStart is when a run plugin's process started its block.
	blockStart time.Time
}

func (h *Host) started(r Running, proc *os.Process) *running {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running == nil {
		h.running = map[int]*running{}
	}
	e := &running{host: h, r: r, start: time.Now(), proc: proc}
	h.running[r.PID] = e
	return e
}

// ended forgets e, and reports whether it was killed.
func (h *Host) ended(e *running) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.running, e.r.PID)
	return e.killed
}

// Running lists the renders h started that are going on, oldest first.
func (h *Host) Running() []Running {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Running
	for _, e := range h.running {
		if e.host == h {
			r := e.r
			r.Secs = int(time.Since(e.start).Seconds())
			if r.Runs && !r.Idle {
				r.BlockSecs = int(time.Since(e.blockStart).Seconds())
			}
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b Running) int { return b.Secs - a.Secs })
	return out
}

// Kill kills the render h started in process pid, which then shows
// its fence as code, or the run plugin's process, whose block fails and
// whose workspace is gone, and reports whether there was one.
func (h *Host) Kill(pid int) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	e, ok := h.running[pid]
	if ok && e.host == h {
		e.killed = true
	}
	h.mu.Unlock()
	if !ok || e.host != h {
		return false
	}
	return e.proc.Kill() == nil
}
