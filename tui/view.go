package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"github.com/gdey/markdownshell/doc"
	"github.com/gdey/markdownshell/docroot"
	"github.com/gdey/markdownshell/render"
	"github.com/gdey/markdownshell/run"
	"github.com/gdey/markdownshell/termimg"
	"github.com/gdey/markdownshell/termsafe"
	"github.com/gdey/markdownshell/weblink"
)

var (
	accent      = lipgloss.AdaptiveColor{Light: "#5A3FC0", Dark: "#B4A2FF"}
	runningCol  = lipgloss.AdaptiveColor{Light: "#9A6700", Dark: "#E3B341"}
	okCol       = lipgloss.AdaptiveColor{Light: "#1A7F37", Dark: "#3FB950"}
	failCol     = lipgloss.AdaptiveColor{Light: "#CF222E", Dark: "#F85149"}
	dimCol      = lipgloss.AdaptiveColor{Light: "#6E7781", Dark: "#8B949E"}
	titleStyle  = lipgloss.NewStyle().Bold(true)
	dirtyStyle  = lipgloss.NewStyle().Foreground(runningCol)
	statusStyle = lipgloss.NewStyle().Foreground(dimCol)
	helpStyle   = lipgloss.NewStyle().Foreground(dimCol)
	promptStyle = lipgloss.NewStyle().Bold(true).Foreground(runningCol)
	stderrStyle = lipgloss.NewStyle().Foreground(failCol)
	savedStyle  = lipgloss.NewStyle().Foreground(dimCol)
	tagStyle    = lipgloss.NewStyle().Foreground(dimCol)
	secretStyle = lipgloss.NewStyle().Foreground(runningCol)
	// envBannerStyle marks a file that brings in more than the base set:
	// worth knowing, not an error.
	envBannerStyle = lipgloss.NewStyle().Foreground(runningCol).Reverse(true).Padding(0, 1)
	bannerStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFFFFF")).Background(runningCol).Padding(0, 1)
)

// refresh redraws the document into the viewport, noting where each
// block starts and ends.
func (m *Model) refresh() {
	if !m.ready {
		return
	}
	m.vp.Height = m.vpHeight()
	m.secretVars = m.sess.SecretVars()
	var buf strings.Builder
	m.tops, m.bots = map[int]int{}, map[int]int{}
	m.agoNext = time.Time{}
	line, blank := 0, true
	add := func(s string) {
		s = strings.TrimRight(s, "\n")
		if s == "" {
			return
		}
		buf.WriteString(s)
		buf.WriteByte('\n')
		line += strings.Count(s, "\n") + 1
		blank = false
	}
	gap := func() {
		if !blank {
			buf.WriteByte('\n')
			line++
			blank = true
		}
	}
	pieces := render.Pieces(m.d, m.results, render.Options{Env: m.opts.Run.Environ, Draw: m.pluginDrawing})
	for n, p := range m.parts {
		if p.block < 0 {
			add(m.prose(pieces, n == 0, p))
			continue
		}
		gap()
		m.tops[p.block] = line
		add(m.block(p.block))
		m.bots[p.block] = line
		gap()
	}
	m.vp.SetContent(buf.String())
}

// prose draws part p's pieces, leaving out the front matter at the top.
func (m *Model) prose(pieces [][]byte, top bool, p part) string {
	src := string(bytes.Join(pieces[p.from:p.to], nil))
	if top {
		fm := m.d.Src[m.d.FrontMatter.Start:m.d.FrontMatter.End]
		src = strings.TrimPrefix(strings.TrimLeft(src, "\n"), string(fm))
	}
	return m.markdown(src)
}

// markdown draws md with glamour, once per text and width. Control
// characters in md other than color escapes are shown as text first:
// glamour passes them through to the terminal (see termsafe.Styled).
func (m *Model) markdown(md string) string {
	md = strings.TrimSpace(md)
	if s, ok := m.md[md]; ok {
		return s
	}
	out := termsafe.Styled(md)
	if md != "" {
		r, err := glamour.NewTermRenderer(glamour.WithStandardStyle(m.opts.Style), glamour.WithWordWrap(max(m.docWidth()-4, 20)))
		if err == nil {
			if s, err := r.Render(out); err == nil {
				out = strings.Trim(s, "\n")
			}
		}
	}
	m.md[md] = out
	return out
}

// block draws block i: a header, its code in a box, and its output.
func (m *Model) block(i int) string {
	b := m.d.Blocks[i]
	r := m.results[i]
	selected := m.cur() == i
	running := m.active == i

	border := dimCol
	switch {
	case m.prompt != nil && m.prompt.block == b, running, m.bg[i], m.asking() != nil && m.asking().q.Block == b:
		border = runningCol
	case selected:
		border = accent
	}

	marker := "  "
	if selected {
		marker = lipgloss.NewStyle().Foreground(accent).Render("▶ ")
	}
	// The language, id and attributes come from the document, so they
	// are shown as the code is.
	head := marker + titleStyle.Render(termsafe.Visible(b.Lang))
	if b.IsInclude() {
		head += tagStyle.Render(" include " + termsafe.Visible(b.Attrs["file"]))
	} else {
		head += " " + lipgloss.NewStyle().Foreground(accent).Render("#"+termsafe.Visible(b.ID))
	}
	if tags := tagsOf(b); tags != "" {
		head += " " + tagStyle.Render(termsafe.Visible(tags))
	}
	if st := m.state(i, r); st != "" {
		head += "  " + st
	}

	body := strings.TrimRight(b.Body, "\n")
	if b.IsInclude() && r.Ran && r.Err == nil {
		body = strings.TrimRight(string(r.Stdout), "\n")
		if inc, _ := b.Include(); inc.Numbered {
			body = strings.TrimRight(render.NumberLines(body, max(r.FirstLine, 1)), "\n")
		}
	}
	w := max(m.docWidth()-4, 10)
	out := head
	// Code hidden with the Code switch, or masked as a secret, still
	// shows while its block asks to run, so the question is never asked
	// about unseen code.
	asking := m.prompt != nil && m.prompt.block == b
	maskCode, maskOutput := m.masked(i)
	if !m.shown.HideCode || asking {
		code := clean(termsafe.Visible(body))
		if maskCode && !asking {
			code = m.secretMask(i)
		}
		out += "\n" + lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(border).
			Padding(0, 1).
			MarginLeft(2).
			Width(w-2).
			Render(code)
	}
	// A confirm question is asked in the block's card, under its code, as
	// in mdsh-gui.
	// So is the question whether to run a block another depends on.
	if m.prompt != nil && m.prompt.block == b {
		q := b.Attrs["confirm"]
		if q == "" {
			q = "Run this block?"
		}
		keys := "[r]un  s[k]ip  [o]nly blocks without saved output  [s]top"
		if m.prompt.of != nil {
			q = fmt.Sprintf("%s depends on this block, which hasn't run. Run it first?", m.d.Label(m.prompt.of))
			if c := b.Attrs["confirm"]; c != "" {
				// Run answers the block's own confirm too, so its
				// question is asked here, not a milder one.
				q = fmt.Sprintf("%s depends on this block, which hasn't run. It asks: %s Run it first?", m.d.Label(m.prompt.of), c)
			}
			keys = "[r]un  s[k]ip  [s]top"
		}
		if m.prompt.of != nil && m.prompt.why != "" {
			q = fmt.Sprintf("%s depends on this block, which %s. Run it anyway? Skip goes on as if it had run.", m.d.Label(m.prompt.of), run.OffReason(b, m.prompt.why))
		}
		if termsafe.HasControl(b.Body) {
			q = "This block's code has control characters, shown as ^X or <U+XXXX>. " + q
		}
		out += "\n" + lipgloss.NewStyle().MarginLeft(4).Width(w-2).Render(
			promptStyle.Render(termsafe.Visible(q))+"\n"+helpStyle.Render(keys))
	}
	// So is a question the block asked with mdsh ctl.
	if a := m.askView(i, w); a != "" {
		out += "\n" + a
	}
	// A tty block runs in a terminal in its card, as in mdsh-gui.
	if m.termBlock == i && !m.hist.running {
		return out + "\n" + lipgloss.NewStyle().MarginLeft(4).Render(m.paneView())
	}
	// So does a background tty block, while other blocks run.
	if m.bgPanes[i] != nil {
		return out + "\n" + lipgloss.NewStyle().MarginLeft(4).Render(m.bgPaneView(i))
	}
	if m.shown.HideOutput {
		return out
	}
	if o := m.output(i, r, w); o != "" {
		if maskOutput {
			o = m.secretMask(i)
		}
		out += "\n" + lipgloss.NewStyle().MarginLeft(4).Render(o)
	}
	if e := m.earlier(b, w); e != "" {
		if maskOutput {
			// The count, but not what a secret printed before.
			e, _, _ = strings.Cut(e, "\n")
		}
		out += "\n" + lipgloss.NewStyle().MarginLeft(4).Render(e)
	}
	return out
}

// secret says whether block i's code, and its output, may hold a
// secret: both for a block marked secret, the output for one whose code
// names a variable mdsh ctl set --secret made, as mdsh-gui masks them.
func (m *Model) secret(i int) (code, output bool) {
	b := m.d.Blocks[i]
	if b.Attrs.Has("secret") {
		return true, true
	}
	return false, run.NamesAny(b.Body, m.secretVars)
}

// masked is secret, but nothing is masked in the selected block once x
// has shown it. Moving off it masks it again.
func (m *Model) masked(i int) (code, output bool) {
	if m.secretShown == i+1 && m.cur() == i {
		return false, false
	}
	return m.secret(i)
}

// secretMask stands for block i's masked code or output (finding 9 of
// the v1.4.0 security review).
func (m *Model) secretMask(i int) string {
	how := "select the block and press x to show it"
	if m.cur() == i {
		how = "x shows it"
	}
	return secretStyle.Render("•••••••• secret") + helpStyle.Render(" · "+how)
}

// tagsOf lists the attributes worth seeing at a glance.
func tagsOf(b *doc.Block) string {
	var tags []string
	for _, a := range []string{"env", "wd", "out", "timeout", "run"} {
		if v, ok := b.Attrs[a]; ok && v != "" {
			tags = append(tags, a+"="+v)
		}
	}
	for _, a := range []string{"background", "tty", "confirm", "skip", "always", "secret"} {
		if b.Attrs.Has(a) {
			tags = append(tags, a)
		}
	}
	if inc, err := b.Include(); err == nil && b.IsInclude() {
		switch {
		case inc.Match != "":
			tags = append(tags, fmt.Sprintf("match %q", inc.Match))
		case inc.Symbol != "":
			tags = append(tags, "symbol "+inc.Symbol)
		case inc.From > 0 || inc.To > 0:
			tags = append(tags, fmt.Sprintf("lines %d-%d", max(inc.From, 1), inc.To))
		}
	}
	return strings.Join(tags, " ")
}

// state is the block's status for its header.
func (m *Model) state(i int, r *run.Result) string {
	switch {
	case m.active == i:
		return lipgloss.NewStyle().Foreground(runningCol).Render("running… "+m.elapsed(i)) + m.statusChip(i)
	case m.bg[i]:
		return lipgloss.NewStyle().Foreground(runningCol).Render("running in the background… "+m.elapsed(i)) + m.statusChip(i)
	case m.prompt != nil && m.index[m.prompt.block] == i:
		return lipgloss.NewStyle().Foreground(runningCol).Render("waiting for an answer")
	case r.Ran && errors.Is(r.Err, context.Canceled):
		return lipgloss.NewStyle().Foreground(failCol).Render("✗ stopped")
	case r.Ran && r.Err != nil:
		return lipgloss.NewStyle().Foreground(failCol).Render("✗ " + r.Err.Error())
	case r.Ran && r.Failed():
		return lipgloss.NewStyle().Foreground(failCol).Render(fmt.Sprintf("✗ exit %d", r.ExitStatus())) + took(r) + m.ranAgo(r)
	case r.Ran && r.Warning != "":
		// An include whose match= or symbol= found nothing.
		return lipgloss.NewStyle().Foreground(runningCol).Render("! " + termsafe.Visible(strings.TrimPrefix(r.Warning, "include: ")))
	case r.Ran && !r.Block.IsInclude() && run.Stale(m.d, m.results)[i]:
		// A block it depends on ran again, or was cleared, since.
		return lipgloss.NewStyle().Foreground(runningCol).Render("✓ stale") + took(r) + m.ranAgo(r)
	case r.Ran && !r.Block.IsInclude():
		return lipgloss.NewStyle().Foreground(okCol).Render("✓") + took(r) + m.ranAgo(r)
	case r.Skipped && run.Runnable(r.Block):
		return tagStyle.Render("skipped")
	}
	return ""
}

// output is what shows under block i: live output while it runs, its
// result once it ran, or the output saved in the file.
func (m *Model) output(i int, r *run.Result, w int) string {
	wrap := lipgloss.NewStyle().Width(max(w-2, 10))
	if chunks, ok := m.live[i]; ok {
		var b strings.Builder
		for _, c := range chunks {
			s := clean(c.data)
			if c.stderr {
				s = stderrStyle.Render(s)
			}
			b.WriteString(s)
		}
		return wrap.Render(strings.TrimRight(b.String(), "\n"))
	}
	if r.Ran && r.HTTP != nil {
		if s, ok := m.httpOutput(r.Block, r, string(r.Stdout)); ok {
			return wrap.Render(s)
		}
	}
	if r.Ran && !r.Block.IsInclude() {
		var parts []string
		if r.Image != "" {
			label := "image: "
			if run.OutKind(r.Block) == "recording" {
				label = "recording: "
			}
			parts = append(parts, savedStyle.Render(label+r.Image))
		} else if run.OutKind(r.Block) == "markdown" {
			if s := m.markdown(string(r.Stdout)); s != "" {
				parts = append(parts, s)
			}
		} else if s := strings.TrimRight(clean(markCopyable(string(r.Stdout))), "\n"); s != "" {
			parts = append(parts, links(r.Block, s))
		}
		if s := strings.TrimRight(clean(string(r.Stderr)), "\n"); s != "" {
			parts = append(parts, stderrStyle.Render(s))
		}
		out := wrap.Render(strings.Join(parts, "\n"))
		if p := m.preview(r.Image, w-2); p != "" {
			out += "\n" + p
		}
		if r.Image == "" && run.OutKind(r.Block) == "markdown" {
			if p := m.previews(string(r.Stdout), w-2); p != "" {
				out += "\n" + p
			}
		}
		return out
	}
	b := m.d.Blocks[i]
	if b.IsHTTP() && b.HasOutput() {
		if s, ok := m.httpOutput(b, nil, savedResponse(b, m.d.Src)); ok {
			return wrap.Render(savedStyle.Render(m.savedLabel(b, "saved response")) + "\n" + s)
		}
	}
	if b.HasOutput() {
		cur := b.CurrentOutput()
		out := saved(m.d.Src[cur.Start:cur.End])
		if run.OutKind(b) == "markdown" {
			s := savedStyle.Render(m.savedLabel(b, "saved output")) + "\n" + m.markdown(out)
			if p := m.previews(out, w-2); p != "" {
				s += "\n" + p
			}
			return s
		}
		if link := imageLink(out); link != "" {
			s := savedStyle.Render(m.savedLabel(b, "saved output") + " " + link)
			if p := m.preview(link, w-2); p != "" {
				s += "\n" + p
			}
			return s
		}
		return wrap.Render(savedStyle.Render(m.savedLabel(b, "saved output") + "\n" + links(b, clean(termsafe.Styled(markCopyable(out))))))
	}
	return ""
}

// imageRE finds a markdown image link.
var imageRE = regexp.MustCompile(`!\[[^\]]*\]\(([^)\s]+)\)`)

// imageLink returns the target of the first image link in md, or "".
func imageLink(md string) string {
	if m := imageRE.FindStringSubmatch(md); m != nil {
		return m[1]
	}
	return ""
}

// previews draws every image md links to, as preview does, one under
// the other: a block's Markdown output can show several, such as an
// octave block's plots.
func (m *Model) previews(md string, cols int) string {
	var out []string
	for _, l := range imageRE.FindAllStringSubmatch(md, -1) {
		if p := m.preview(l[1], cols); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n")
}

// imagePath resolves link, relative to the document, for termimg.Load.
func (m *Model) imagePath(link string) string {
	// A recording's #frame=N is for still pages; the preview is the
	// last frame.
	if !strings.HasPrefix(link, "data:") {
		link, _, _ = strings.Cut(link, "#")
	}
	if link == "" || strings.HasPrefix(link, "data:") || filepath.IsAbs(link) {
		return link
	}
	return filepath.Join(filepath.Dir(m.opts.Run.File), filepath.FromSlash(link))
}

// imageRoot is the folder image previews must stay in, as reports and
// includes do: the document's folder, or "" with --allow-outside. See
// package docroot.
func (m *Model) imageRoot() string {
	if m.opts.Run.AllowOutside {
		return ""
	}
	return docroot.Root(filepath.Dir(m.opts.Run.File))
}

// preview draws the image at link as half blocks at most cols wide, or
// returns "" when previews are off or the image can't be read. Previews
// are cached by link, the root, the file's time and the width.
func (m *Model) preview(link string, cols int) string {
	if !m.opts.Images || link == "" {
		return ""
	}
	path := m.imagePath(link)
	root := m.imageRoot()
	key := fmt.Sprintf("%s|%s|%d", root, path, cols)
	if !strings.HasPrefix(path, "data:") {
		info, err := os.Stat(path)
		if err != nil {
			return ""
		}
		key += "|" + info.ModTime().String()
	}
	if s, ok := m.images[key]; ok {
		return s
	}
	s := ""
	if img, err := termimg.Load(root, path); err == nil {
		s = termimg.HalfBlocks(img, min(cols, previewCols), previewRows)
	}
	m.images[key] = s
	return s
}

// The largest preview, in cells.
const previewCols, previewRows = 64, 16

// links makes the web addresses in s, block b's output, OSC 8 links,
// which a terminal that knows them lets you click, if b has the links
// attribute.
func links(b *doc.Block, s string) string {
	if !b.Attrs.Has(weblink.Attr) {
		return s
	}
	return weblink.OSC8(s)
}

// saved is output saved in the file without its output fences and
// region markers.
func saved(src []byte) string {
	var lines []string
	for _, l := range strings.Split(string(src), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") || strings.HasPrefix(t, "<!-- mdsh") {
			continue
		}
		lines = append(lines, l)
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// clean turns tabs into spaces and drops carriage returns, control
// characters and escape sequences, keeping newlines and color escapes
// (SGR), so output can't upset the layout, write the clipboard, set the
// title, make a link or move the cursor (see termsafe.SGROnly). Output
// saved in the file goes through termsafe.Styled first, which shows
// those sequences as text instead.
func clean(s string) string {
	return termsafe.SGROnly(strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == 0x1b:
			return r
		case r < 0x20, r == 0x7f:
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\t", "    ")))
}

// elapsed is how long running block i has run, to the second, and its
// timeout= when it has one: 12s, or 12s / 1m.
func (m *Model) elapsed(i int) string {
	t, ok := m.started[i]
	if !ok {
		return ""
	}
	s := runTime(time.Since(t).Truncate(time.Second))
	if v, ok := m.d.Blocks[i].Attrs["timeout"]; ok {
		s += " / " + v
	}
	return s
}

// took is how long a block that ran took, after its state, or "" when
// that isn't known.
// ranAgo says how long ago block r's run this session started, after
// how long it took: " · 3 mins ago".
func (m *Model) ranAgo(r *run.Result) string {
	if w := m.ago(r.Start); w != "" {
		return tagStyle.Render(" · " + w)
	}
	return ""
}

// savedLabel is the dim line over block b's saved output, what with
// how long ago its run started, when the file saved that: "saved
// output, 3 mins ago:".
func (m *Model) savedLabel(b *doc.Block, what string) string {
	if t, err := time.Parse(time.RFC3339, b.CurrentAt); err == nil {
		return what + ", " + m.ago(t) + ":"
	}
	return what + ":"
}

// ago is runAgo from now, and notes when its words change, so the view
// is drawn again then (see agoNext).
func (m *Model) ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	w, next := runAgo(t, time.Now())
	if m.agoNext.IsZero() || next.Before(m.agoNext) {
		m.agoNext = next
	}
	return w
}

func took(r *run.Result) string {
	if r.Duration <= 0 {
		return ""
	}
	return tagStyle.Render(" " + runTime(r.Duration))
}

// runTime says d to a tenth of a second under a minute, as 12.3s or,
// to the second, 12s, and to the second past it, as 1m 05s or
// 1h 02m 05s.
func runTime(d time.Duration) string {
	if d < time.Minute {
		if d%time.Second == 0 {
			return fmt.Sprintf("%ds", d/time.Second)
		}
		return fmt.Sprintf("%.1fs", float64(d.Truncate(100*time.Millisecond))/float64(time.Second))
	}
	s := int(d / time.Second)
	if s < 3600 {
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %02dm %02ds", s/3600, s/60%60, s%60)
}
