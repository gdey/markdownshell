package run

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/pluginabi"
)

// runs is the session's plugin runs, made on the first use. It is nil
// when the session has no plugins.
func (s *Session) runs() PluginRuns {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.plugins == nil && s.opts.Plugins != nil {
		s.plugins = s.opts.Plugins.Runs()
	}
	return s.plugins
}

// runsWith names the plugin enabled for lang, or "" when there is
// none, or no plugins.
func (s *Session) runsWith(lang string) string {
	if runs := s.runs(); runs != nil {
		return runs.RunsWith(lang)
	}
	return ""
}

// killRunners kills the plugin process running a block, if one is,
// and reports whether one was.
func (s *Session) killRunners() bool {
	s.runMu.Lock()
	p := s.plugins
	s.runMu.Unlock()
	return p != nil && p.Kill()
}

// closeRunners ends the session's plugin processes, and their
// workspaces.
func (s *Session) closeRunners() {
	s.runMu.Lock()
	p := s.plugins
	s.plugins = nil
	s.runMu.Unlock()
	if p != nil {
		p.Close()
	}
}

// runPlugin runs block b, whose language a runner runs and either no
// interpreter mdsh carries does or a plugin is enabled for, with the
// plugin enabled for it, and
// puts what it did in r. A block no plugin runs, or whose plugin may
// not run, fails without running: it is never run on a shell, nor
// shown as code as if it had run. It returns the version of the plugin
// that ran it, if one did.
func (s *Session) runPlugin(ctx context.Context, b *doc.Block, r *Result) (version string) {
	r.Ran = true
	d, opts := s.d, s.opts
	environ := octaveEnviron(d, b, opts, TopEnv(d, opts))
	var secrets []string
	for _, in := range d.Blocks {
		if name, _, ok := in.Var(); ok && in.Attrs.Has("secret") {
			secrets = append(secrets, name)
		}
	}
	kind, rel := outKind(b)
	attrs := maps.Clone(map[string]string(b.Attrs))
	if attrs == nil {
		attrs = map[string]string{}
	}
	delete(attrs, "#")
	req := pluginabi.RunRequest{Lang: b.Lang, ID: b.ID, Name: d.Label(b), Body: b.Body, Line: bodyLine(d, b), Attrs: attrs, Out: kind, Figures: pluginabi.FigurePNG, Env: environ, Vars: s.wanted[b.ID]}
	if kind == "image" && strings.EqualFold(filepath.Ext(rel), ".svg") {
		req.Figures = pluginabi.FigureSVG
	}
	budget := pluginabi.RunTimeout
	if t, ok := b.Attrs["timeout"]; ok {
		dur, err := time.ParseDuration(t)
		if err != nil {
			r.Err = fmt.Errorf("timeout: %w", err)
			return ""
		}
		budget = dur
	}
	req.Timeout = int(max(budget/time.Millisecond, 1))
	runs := s.runs()
	if runs == nil {
		r.Status, r.Err = 1, fmt.Errorf("nothing here runs %s: plugins are off", b.Lang)
		return ""
	}
	streamed := false
	ran, version, err := runs.Run(ctx, req, secrets, func(l pluginabi.Stream) {
		switch l.Stream {
		case pluginabi.StreamStdout:
			streamed = true
			s.emit(Event{Kind: Stdout, Block: b, Data: []byte(l.Data)})
		case pluginabi.StreamStderr:
			streamed = true
			s.emit(Event{Kind: Stderr, Block: b, Data: []byte(l.Data)})
		}
	})
	if err != nil {
		r.Status = 1
		r.Err = err
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			r.Err = errors.Join(r.Err, context.Canceled)
		}
		return ""
	}
	r.Status = ran.Status
	if ran.TimedOut {
		r.Status = max(r.Status, 1)
		r.TimedOut = true
		r.Err = fmt.Errorf("timed out after %s", budget)
	}
	if len(req.Vars) > 0 {
		r.Vars = ran.Vars
	}
	out, errs := ran.Stdout, ran.Stderr
	if ran.Note != "" {
		errs += runs.RunsWith(b.Lang) + ": " + strings.TrimRight(ran.Note, "\n") + "\n"
	}
	figs := make([]figure, 0, len(ran.Figures))
	for _, f := range ran.Figures {
		data, _ := base64.StdEncoding.DecodeString(f.Data)
		figs = append(figs, figure{f.Number, f.MIME, f.Alt, data})
	}
	switch kind {
	case "image":
		if len(figs) == 0 {
			if r.Err == nil && r.Status == 0 {
				r.Err = errors.New("out=image: the block drew no figure")
			}
			break
		}
		f := figs[0]
		ext := ".svg"
		if f.MIME == "image/png" {
			ext = ".png"
		}
		rel, rerr := resolveRes(rel, opts)
		if rerr == nil {
			r.Image, rerr = saveAsset(b, rel, f.Data, f.MIME, ext, opts)
		}
		if r.Err == nil {
			r.Err = rerr
		}
		if len(figs) > 1 {
			errs = fmt.Sprintf("out=image shows figure %d of the %d the block drew: out=markdown shows them all\n", f.Number, len(figs)) + errs
		}
	case "markdown":
		md, ferr := withFigures(b, out, figs, opts)
		if ferr != nil && r.Err == nil {
			r.Err = ferr
		}
		out = md
	}
	r.Stdout = []byte(out)
	r.Stderr = nil
	if errs != "" {
		r.Stderr = []byte(errs)
	}
	// What streamed showed as it came; a plugin that didn't stream
	// shows it now, as a block mdsh runs itself does.
	if !streamed {
		if out != "" {
			s.emit(Event{Kind: Stdout, Block: b, Data: r.Stdout})
		}
		if errs != "" {
			s.emit(Event{Kind: Stderr, Block: b, Data: r.Stderr})
		}
	}
	if b.SpillsOutput() {
		if err := spill(d, b, r, opts); err != nil && r.Err == nil {
			r.Err = err
		}
	}
	return version
}

// figure is a figure a plugin's block drew, decoded.
type figure struct {
	Number    int
	MIME, Alt string
	Data      []byte
}

// figLink is a link to a figure a plugin's Markdown makes: fig:N.
var figLink = regexp.MustCompile(`\]\(fig:(\d+)\)`)

// withFigures saves figs, the figures block b drew, under the
// document's assets and points md's fig:N links at them; one md
// doesn't link is linked at its end, as mdsh's own interpreter does.
func withFigures(b *doc.Block, md string, figs []figure, opts Options) (string, error) {
	links := map[int]string{}
	var firstErr error
	for _, f := range figs {
		ext := ".svg"
		if f.MIME == "image/png" {
			ext = ".png"
		}
		rel := filepath.ToSlash(filepath.Join(assetsDir(opts), fmt.Sprintf("%s-fig%d%s", b.ID, f.Number, ext)))
		link, err := saveAsset(b, rel, f.Data, f.MIME, ext, opts)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		links[f.Number] = link
	}
	used := map[int]bool{}
	md = figLink.ReplaceAllStringFunc(md, func(m string) string {
		n, _ := strconv.Atoi(figLink.FindStringSubmatch(m)[1])
		link, ok := links[n]
		if !ok {
			return m
		}
		used[n] = true
		return "](" + link + ")"
	})
	var sb strings.Builder
	sb.WriteString(md)
	for _, f := range figs {
		link, ok := links[f.Number]
		if !ok || used[f.Number] {
			continue
		}
		if sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n\n") {
			if !strings.HasSuffix(sb.String(), "\n") {
				sb.WriteByte('\n')
			}
			sb.WriteByte('\n')
		}
		fmt.Fprintf(&sb, "![%s](%s)\n", mdAlt(f.Alt), link)
	}
	return sb.String(), firstErr
}
