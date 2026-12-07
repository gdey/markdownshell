package main

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gdey/markdownshell/plugin"
)

// echoPlugin builds plugin/testdata/echo into a plugin folder, and
// points mdsh's config and cache folders at new ones.
func echoPlugin(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	t.Setenv("LocalAppData", filepath.Join(home, "LocalAppData"))
	src := filepath.Join("..", "..", "plugin", "testdata", "echo")
	dir := t.TempDir()
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", filepath.Join(dir, plugin.ModuleFile), ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the echo plugin: %v\n%s", err, out)
	}
	mf, err := os.ReadFile(filepath.Join(src, plugin.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	mf = append(mf, "\n[[settings]]\nname = \"size\"\nkind = \"choice\"\nchoices = [\"small\", \"large\"]\nhelp = \"how large it draws\"\n"...)
	if err := os.WriteFile(filepath.Join(dir, plugin.ManifestFile), mf, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, plugin.ReadmeFile), []byte("# echo\n\nDraws an echo fence.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func mdshOK(t *testing.T, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := mdsh(args, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("mdsh %v: exit %d\n%s%s", args, code, out.String(), errOut.String())
	}
	return out.String()
}

func TestPluginCommands(t *testing.T) {
	src := echoPlugin(t)
	auditFile := filepath.Join(t.TempDir(), "audit.jsonl")

	out := mdshOK(t, "plugin", "--audit", auditFile, "install", src)
	if !strings.Contains(out, "Installed echo 1.0.0") || !strings.Contains(out, "It is off") {
		t.Errorf("install:\n%s", out)
	}
	out = mdshOK(t, "plugin", "list")
	if !strings.Contains(out, "echo") || !strings.Contains(out, "off") {
		t.Errorf("list:\n%s", out)
	}

	doc := filepath.Join(t.TempDir(), "d.md")
	os.WriteFile(doc, []byte("# Doc\n\n```echo {#pic}\nhello\n```\n\n```d2\na -> b\n```\n"), 0o644)
	if out := mdshOK(t, "-n", "--color=never", doc); !strings.Contains(out, "```echo {#pic}\nhello\n```") {
		t.Errorf("drawn while off:\n%s", out)
	}

	var errOut bytes.Buffer
	if code := mdsh([]string{"plugin", "enable", "echo", "sh"}, nil, &bytes.Buffer{}, &errOut); code == 0 || !strings.Contains(errOut.String(), "doesn't draw sh") {
		t.Errorf("enable sh: %d %s", code, errOut.String())
	}
	mdshOK(t, "plugin", "--audit", auditFile, "enable", "echo", "echo")

	// The printout draws it as text, once, in place of the code.
	runAudit := filepath.Join(t.TempDir(), "run.jsonl")
	out = mdshOK(t, "-n", "--color=never", "--audit", runAudit, doc)
	if !strings.Contains(out, "```text\ndrawn: hello\n```") || strings.Contains(out, "```echo") {
		t.Errorf("printout:\n%s", out)
	}
	if !strings.Contains(out, "```d2\na -> b\n```") {
		t.Errorf("d2, not enabled, wasn't left as code:\n%s", out)
	}
	if log, _ := os.ReadFile(runAudit); !bytes.Contains(log, []byte(`"event":"plugin.render"`)) || !bytes.Contains(log, []byte(`"event":"plugin.load"`)) {
		t.Errorf("run audit:\n%s", log)
	}
	if out := mdshOK(t, "-n", "--color=never", "--render-plugins=false", doc); !strings.Contains(out, "```echo {#pic}\nhello\n```") {
		t.Errorf("--render-plugins=false:\n%s", out)
	}

	// An HTML report draws its HTML, cleaned.
	page := filepath.Join(t.TempDir(), "r.html")
	mdshOK(t, "-n", "--html", page, doc)
	html, _ := os.ReadFile(page)
	if !bytes.Contains(html, []byte(`<figure class="plugin"><p>hello</p></figure>`)) || bytes.Contains(html, []byte("<script")) || bytes.Contains(html, []byte("onclick")) {
		t.Errorf("html:\n%s", html)
	}
	pdfFile := filepath.Join(t.TempDir(), "r.pdf")
	mdshOK(t, "-n", "--pdf", pdfFile, doc)
	if pdf, _ := os.ReadFile(pdfFile); !bytes.Contains(pdf, []byte("/Subtype /Image")) {
		t.Error("the PDF has no image")
	}

	// Settings › Render in printouts, off: the printout shows the code,
	// reports still draw.
	path, _ := plugin.StorePath()
	plugin.OpenStore(path).SetPrintouts(false)
	if out := mdshOK(t, "-n", "--color=never", doc); !strings.Contains(out, "```echo {#pic}\nhello\n```") {
		t.Errorf("printouts off:\n%s", out)
	}
	plugin.OpenStore(path).SetPrintouts(true)

	// A fault shows the code with a note under it.
	os.WriteFile(doc, []byte("```echo\nexit 4\n```\n"), 0o644)
	if out := mdshOK(t, "-n", "--color=never", doc); !strings.Contains(out, "```echo\nexit 4\n```\n\n*echo: exited with status 4: giving up as asked*") {
		t.Errorf("fault:\n%s", out)
	}

	// A plugin changed on disk isn't loaded until approved.
	dir, _ := plugin.Dir()
	os.WriteFile(filepath.Join(dir, "echo", "NOTES.md"), []byte("new"), 0o644)
	if out := mdshOK(t, "plugin", "list"); !strings.Contains(out, "changed on disk") {
		t.Errorf("list after a change:\n%s", out)
	}
	os.WriteFile(doc, []byte("```echo\nhi\n```\n"), 0o644)
	if out := mdshOK(t, "-n", "--color=never", doc); !strings.Contains(out, "changed on disk") || strings.Contains(out, "drawn:") {
		t.Errorf("changed:\n%s", out)
	}
	if out := mdshOK(t, "plugin", "approve", "echo"); !strings.Contains(out, "added    NOTES.md") {
		t.Errorf("approve:\n%s", out)
	}
	if out := mdshOK(t, "-n", "--color=never", doc); !strings.Contains(out, "drawn: hi") {
		t.Errorf("approved:\n%s", out)
	}
	if out := mdshOK(t, "plugin", "info", "echo"); !strings.Contains(out, "draws here  echo") || !strings.Contains(out, "sha256") {
		t.Errorf("info:\n%s", out)
	}
	if out := mdshOK(t, "plugin", "readme", "echo"); out != "# echo\n\nDraws an echo fence.\n" {
		t.Errorf("readme: %q", out)
	}
	if out := mdshOK(t, "plugin", "info", "echo"); !strings.Contains(out, "size  small (default)  one of small, large: how large it draws") {
		t.Errorf("info settings:\n%s", out)
	}
	if out := mdshOK(t, "plugin", "--audit", auditFile, "set", "echo", "size=large"); out != "echo: size is large\n" {
		t.Errorf("set: %q", out)
	}
	if code := mdsh([]string{"plugin", "set", "echo", "size=huge"}, nil, &bytes.Buffer{}, &errOut); code == 0 || !strings.Contains(errOut.String(), "one of small, large") {
		t.Errorf("set size=huge: %d %s", code, errOut.String())
	}
	if out := mdshOK(t, "plugin", "--audit", auditFile, "reset", "echo", "size"); out != "echo: size is small (default)\n" {
		t.Errorf("reset: %q", out)
	}

	mdshOK(t, "plugin", "--audit", auditFile, "disable", "echo")
	if out := mdshOK(t, "-n", "--color=never", doc); strings.Contains(out, "drawn:") {
		t.Errorf("disabled:\n%s", out)
	}
	mdshOK(t, "plugin", "--audit", auditFile, "remove", "echo")
	if out := mdshOK(t, "plugin", "list"); !strings.Contains(out, "No plugins installed") {
		t.Errorf("list after remove:\n%s", out)
	}

	var events []string
	f, _ := os.Open(auditFile)
	defer f.Close()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		line := sc.Text()
		i := strings.Index(line, `"event":"`)
		rest := line[i+len(`"event":"`):]
		ev := rest[:strings.IndexByte(rest, '"')]
		if strings.Contains(line, `"what":"`) {
			w := line[strings.Index(line, `"what":"`)+len(`"what":"`):]
			ev += " " + w[:strings.IndexByte(w, '"')]
		}
		events = append(events, ev)
	}
	want := "plugin.install|plugin.grant enabled|plugin.grant lang:echo|plugin.setting|plugin.setting|plugin.revoke lang:echo|plugin.revoke enabled|plugin.remove"
	if got := strings.Join(events, "|"); got != want {
		t.Errorf("events:\n%s\nwant\n%s", got, want)
	}
}

func TestPluginSign(t *testing.T) {
	src := echoPlugin(t)
	keyFile := filepath.Join(t.TempDir(), "plugin.key")
	out9 := mdshOK(t, "plugin", "sign", "--new-key", keyFile, "--id", "test-9")
	if !strings.Contains(out9, "plugin/keys/test-9.pub") || !strings.Contains(out9, "fingerprint: SHA256:") {
		t.Errorf("new key: %s", out9)
	}
	if fi, err := os.Stat(keyFile); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file %v %v", fi, err)
	}
	pub, err := os.ReadFile(keyFile + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	k, err := plugin.ParsePublicKey(pub)
	if err != nil || k.ID != "test-9" {
		t.Fatalf("public key %+v %v", k, err)
	}
	if !strings.Contains(out9, k.Fingerprint()) {
		t.Errorf("new key printed another fingerprint than its .pub's %s: %s", k.Fingerprint(), out9)
	}
	if out := mdshOK(t, "plugin", "keys", keyFile+".pub"); !strings.Contains(out, "test-9") || !strings.Contains(out, k.Fingerprint()) {
		t.Errorf("keys FILE: %s", out)
	}
	mdshOK(t, "plugin", "keys")
	var out, errOut bytes.Buffer
	if mdsh([]string{"plugin", "sign", "--new-key", keyFile, "--id", "test-9"}, strings.NewReader(""), &out, &errOut) == 0 {
		t.Error("wrote over a key file")
	}
	if mdsh([]string{"plugin", "sign", src}, strings.NewReader(""), &out, &errOut) == 0 {
		t.Error("signed with no key")
	}

	// This mdsh doesn't carry test-9: signed, then installed as any
	// other plugin, saying so.
	if out := mdshOK(t, "plugin", "sign", src, "--key", keyFile); !strings.Contains(out, "doesn't carry key test-9") {
		t.Errorf("sign: %s", out)
	}
	if _, err := os.Stat(filepath.Join(src, plugin.SigFile)); err != nil {
		t.Fatal(err)
	}
	if out := mdshOK(t, "plugin", "install", src); !strings.Contains(out, "signed by a key this mdsh doesn't know") {
		t.Errorf("install: %s", out)
	}
	if out := mdshOK(t, "plugin", "info", "echo"); !strings.Contains(out, "doesn't know") {
		t.Errorf("info: %s", out)
	}

	// A plugin.sig that isn't one is refused. (One by a key mdsh
	// carries that doesn't match is too: plugin's tests have such a key.)
	if err := os.WriteFile(filepath.Join(src, plugin.SigFile), []byte("nonsense\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if mdsh([]string{"plugin", "install", src}, strings.NewReader(""), &out, &errOut) == 0 {
		t.Errorf("installed a plugin with a plugin.sig that isn't one:\n%s", out.String())
	}
	if !strings.Contains(errOut.String(), "isn't") {
		t.Errorf("refusal: %s", errOut.String())
	}
}
