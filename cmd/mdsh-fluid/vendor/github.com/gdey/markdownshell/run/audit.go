package run

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/env"
	"github.com/gdey/markdownshell/pluginabi"
)

// blockEnv is the name of the env b runs in, "" for the top level.
func blockEnv(b *doc.Block) string { return strings.Trim(b.Attrs["env"], "/") }

func (s *Session) logStart(b *doc.Block) {
	f := audit.Fields{audit.FieldBlock: b.ID, audit.FieldEnv: blockEnv(b)}
	maps.Copy(f, s.pluginFields(b, ""))
	s.opts.Audit.Event(audit.EventBlockStart, f)
}

// pluginFields are the fields block.start and block.end have for a
// block a run plugin runs: the plugin, and its version once it ran.
func (s *Session) pluginFields(b *doc.Block, version string) audit.Fields {
	if s.opts.Audit == nil || b.Runner() == nil || b.IsOctave() {
		return nil
	}
	name := s.runs().RunsWith(b.Lang)
	if name == "" {
		return nil
	}
	f := audit.Fields{pluginabi.FieldPlugin: name}
	if version != "" {
		f[audit.FieldVersion] = version
	}
	return f
}

// logEnd logs the end of b, which started at start, with r.
func (s *Session) logEnd(b *doc.Block, r *Result, start time.Time) {
	s.logEndWith(b, r, start, nil)
}

// logEndWith is logEnd with more fields.
func (s *Session) logEndWith(b *doc.Block, r *Result, start time.Time, more audit.Fields) {
	if s.opts.Audit == nil {
		return
	}
	f := audit.Fields{audit.FieldBlock: b.ID, audit.FieldEnv: blockEnv(b), audit.FieldExit: r.ExitStatus(), audit.FieldMs: time.Since(start).Milliseconds()}
	maps.Copy(f, more)
	if r.Exited {
		f[audit.FieldExited] = true
	}
	if r.Err != nil {
		f[audit.FieldError] = r.Err.Error()
	}
	if r.Request != nil {
		// The request as written: its placeholders' values, headers and
		// bodies stay out of the log.
		f[audit.FieldMethod], f[audit.FieldURL] = r.Request.Method, r.Request.URL
	}
	if r.HTTP != nil {
		f[audit.FieldStatus] = r.HTTP.Code
		var checks []any
		for _, c := range r.HTTP.Checks {
			checks = append(checks, audit.Fields{audit.FieldCheck: c.Text, audit.FieldOK: c.OK})
		}
		if checks != nil {
			f[audit.FieldChecks] = checks
		}
	}
	s.opts.Audit.Event(audit.EventBlockEnd, f)
	if r.Exited {
		s.logShellEnd(b, r)
	}
}

// ShellEnd says why a block's run ended its shell: "timeout" when its
// timeout= did, "stopped" when the run was stopped, or "exit" when the
// block ended it itself, as exit does. The next block in that env
// starts a new shell, without what earlier blocks set there.
func ShellEnd(r *Result) string {
	switch {
	case r.TimedOut:
		return "timeout"
	case errors.Is(r.Err, context.Canceled):
		return "stopped"
	}
	return "exit"
}

// logShellEnd logs that b's run, r, ended its env's shell, and why.
func (s *Session) logShellEnd(b *doc.Block, r *Result) {
	name := blockEnv(b)
	if s.ended == nil {
		s.ended = map[string]bool{}
	}
	s.ended[name] = true
	why := ShellEnd(r)
	if s.killed.Swap(false) {
		why = "killed"
	}
	s.opts.Audit.Event(audit.EventEnvEnd, audit.Fields{audit.FieldEnv: name, audit.FieldBlock: b.ID, audit.FieldReason: why, audit.FieldExit: r.ExitStatus()})
}

// logExited logs that e's shell was found ended, unless the block that
// ended it was logged doing so, before a new one starts in its place.
func (s *Session) logExited(e *env.Env, status int) {
	if s.ended[e.Name] {
		delete(s.ended, e.Name)
		return
	}
	s.opts.Audit.Event(audit.EventEnvEnd, audit.Fields{audit.FieldEnv: e.Name, audit.FieldReason: "died", audit.FieldExit: status})
}

// logSkip logs that b didn't run, and why, with more fields if any.
func (s *Session) logSkip(b *doc.Block, reason string, more audit.Fields) {
	if s.opts.Audit == nil {
		return
	}
	f := audit.Fields{audit.FieldBlock: b.ID, audit.FieldEnv: blockEnv(b), audit.FieldReason: reason}
	for k, v := range more {
		f[k] = v
	}
	s.opts.Audit.Event(audit.EventBlockSkip, f)
}

// condSaw is the fields saying what a false run= condition saw.
func (s *Session) condSaw(c doc.Cond, lookup doc.Lookup) audit.Fields {
	f := audit.Fields{audit.FieldCond: c.Text}
	if c.Ref != nil {
		v, _ := lookup(*c.Ref)
		f[audit.FieldSaw] = v
		if c.Ref.BlockID == "" && !c.Ref.Fact() {
			f[audit.FieldSaw] = s.logValue(c.Ref.Var, v)
		}
	}
	return f
}

// logValue is value, or what stands for it in the log if name is a
// secret variable that ctl set made.
func (s *Session) logValue(name, value string) any {
	if s.ctl != nil {
		s.ctl.mu.Lock()
		v, ok := s.ctl.vars[name]
		s.ctl.mu.Unlock()
		if ok && v.secret {
			return s.opts.Audit.Secret(value)
		}
	}
	return value
}

// logEnv logs an env's shell starting, with the names its share let
// through, or "all" when it has none.
func (s *Session) logEnv(e *env.Env, share, names []string) {
	if e.Parent == nil {
		share = s.d.Options.Env.Share
	}
	var shared any = "all"
	if share != nil {
		shared = names
	}
	f := audit.Fields{audit.FieldEnv: e.Name, audit.FieldShared: shared}
	if s.restarts[e.Name] {
		f[audit.FieldAgain] = true
	}
	if s.restarts == nil {
		s.restarts = map[string]bool{}
	}
	s.restarts[e.Name] = true
	if e.Parent != nil {
		f[audit.FieldParent] = e.Parent.Name
	}
	if e.Shell.Interactive() {
		f[audit.FieldInteractive] = true
		e.Shell.Watch(jobWatcher(s.opts.Audit, e.Name))
	}
	s.opts.Audit.Event(audit.EventEnvStart, f)
}

// jobWatcher logs the changes to an interactive shell's jobs that each
// prompt's state shows: job.stopped when one stops, as by ctrl+z,
// job.backgrounded when one runs in the background, as with & or bg,
// and job.ended when one leaves the table, having ended or been
// brought back with fg and run to its end. A job fg brings back that
// stops again looks the same before and after, so a resume as such
// isn't logged. Jobs are told apart by process group.
func jobWatcher(log *audit.Log, envName string) func(env.Event) {
	known := map[int]env.ShellJob{}
	return func(ev env.Event) {
		if ev.Kind != "state" || ev.State == nil {
			return
		}
		now := map[int]env.ShellJob{}
		for _, j := range ev.State.Jobs {
			if j.State == "done" {
				continue
			}
			now[j.PGID] = j
			was, ok := known[j.PGID]
			f := audit.Fields{audit.FieldEnv: envName, audit.FieldJob: j.N, audit.FieldPGID: j.PGID, audit.FieldCommand: j.Command}
			switch {
			case j.Stopped() && (!ok || !was.Stopped()):
				log.Event(audit.EventJobStopped, f)
			case j.State == "running" && (!ok || was.Stopped()):
				log.Event(audit.EventJobBackgrounded, f)
			}
		}
		for pg, was := range known {
			if _, ok := now[pg]; !ok {
				log.Event(audit.EventJobEnded, audit.Fields{audit.FieldEnv: envName, audit.FieldJob: was.N, audit.FieldPGID: pg, audit.FieldCommand: was.Command})
			}
		}
		known = now
	}
}
