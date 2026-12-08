package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// testKey reads testdata/sign's key id. test-1 is the one useTestKeys
// has mdsh carry; test-2 is one it doesn't know.
func testKey(t *testing.T, id string) PrivateKey {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "sign", id+".key"))
	if err != nil {
		t.Fatal(err)
	}
	k, err := ParsePrivateKey(src)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// useTestKeys has mdsh carry testdata/sign's test-1 for the test, in
// place of keys/.
func useTestKeys(t *testing.T, until time.Time) {
	t.Helper()
	ks, err := LoadKeys(os.DirFS("testdata"), "sign")
	if err != nil || len(ks) != 1 || ks[0].ID != "test-1" {
		t.Fatalf("test keys: %v %v", ks, err)
	}
	ks[0].Until = until
	old := keys
	keys = ks
	t.Cleanup(func() { keys = old })
}

// signedSource is a plugin, "signed", that asks for the needs only
// mdsh's own plugins are given, in a folder of its own.
func signedSource(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	write(t, filepath.Join(src, ManifestFile), []byte(`name = "signed"
version = "1.2.0"
abi = 1
langs = ["signed"]
outputs = ["text/plain"]

[needs]
javascript = true
menu = true
`))
	write(t, filepath.Join(src, ModuleFile), echoModule(t))
	write(t, filepath.Join(src, ReadmeFile), []byte("# signed\n"))
	write(t, filepath.Join(src, PlayerFile), []byte(`parent.postMessage({mdsh: 1, type: "height", px: 40}, "*");`))
	return src
}

func TestKeysEmbedded(t *testing.T) {
	// keys/ parses, whatever it holds: a bad file there would panic at
	// start.
	if _, err := LoadKeys(keyFiles, "keys"); err != nil {
		t.Fatal(err)
	}
}

func TestParsePublicKey(t *testing.T) {
	k := testKey(t, "test-1")
	got, err := ParsePublicKey(append(k.MarshalPublic(), "until: 2027-01-31\n"...))
	if err != nil || got.ID != "test-1" || !got.Public.Equal(k.Public()) || got.Until.Format(time.DateTime) != "2027-01-31 23:59:59" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []string{"", "key: x\n", pubHeader + "\nkey: x\n", pubHeader + "\nkey: x\npublic: AAAA\n", string(k.MarshalPublic()) + "until: soon\n"} {
		if _, err := ParsePublicKey([]byte(bad)); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	d := t.TempDir()
	write(t, filepath.Join(d, "a.pub"), k.MarshalPublic())
	write(t, filepath.Join(d, "b.pub"), k.MarshalPublic())
	write(t, filepath.Join(d, "README.md"), []byte("not a key"))
	if _, err := LoadKeys(os.DirFS(d), "."); err == nil || !strings.Contains(err.Error(), "two files") {
		t.Errorf("a key in two files: %v", err)
	}
}

func TestSignedText(t *testing.T) {
	got := string(SignedText("p", "1.0", map[string]string{"z.txt": "2", SigFile: "x", "a/b": "1"}))
	if want := "p\n1.0\na/b 1\nz.txt 2\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSignature(t *testing.T) {
	k := testKey(t, "test-1")
	s := Signature{Key: k.ID, Sig: make([]byte, 64)}
	got, err := ParseSignature(s.Marshal())
	if err != nil || got.Key != s.Key || string(got.Sig) != string(s.Sig) {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []string{"", "key: a\n", sigHeader + "\nkey: a\n", sigHeader + "\nkey: a\nsig: AAAA\n", sigHeader + "\nnonsense\n"} {
		if _, err := ParseSignature([]byte(bad)); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestSignInstall(t *testing.T) {
	useTestKeys(t, time.Time{})
	src := signedSource(t)
	if err := Sign(src, testKey(t, "test-1"), time.Now()); err != nil {
		t.Fatal(err)
	}
	h, mg, log := signedSetup(t, src)
	in, ok := mg.Store.Grant("signed")
	if !ok || in.Signer != SignerMdsh || in.Key != "test-1" {
		t.Fatalf("grant %+v", in)
	}
	if !mg.Store.Trusted("signed") || mg.Store.IsBundled("signed") {
		t.Error("a signed plugin isn't trusted, or is bundled")
	}
	if f := log.last(EventInstall); f[FieldSigner] != SignerMdsh || f[FieldKey] != "test-1" {
		t.Errorf("plugin.install %v", f)
	}
	// Its needs don't come allowed: the user allows them, as for any
	// installed plugin.
	if g, _ := mg.Store.Grant("signed"); len(g.Allow) != 0 {
		t.Errorf("a signed plugin came with %v allowed", g.Allow)
	}
	for _, n := range []string{NeedJavaScript, NeedMenu} {
		if err := mg.Allow("signed", n, true); err != nil {
			t.Fatal(err)
		}
	}
	p, err := h.Player("signed")
	if err != nil || !p.Trusted || p.Bundled || !p.Menu {
		t.Fatalf("player %+v %v", p, err)
	}
	ins, _ := List(mg.Dir, mg.Store)
	if len(ins) != 1 || !ins[0].Trusted || ins[0].Signer != SignerMdsh || ins[0].Key != "test-1" || ins[0].SignNote != "" {
		t.Errorf("list %+v", ins)
	}

	// Its key revoked by a later mdsh: it runs, as any other plugin.
	keys = nil
	if mg.Store.Trusted("signed") {
		t.Error("trusted after its key was dropped")
	}
	if p, err := h.Player("signed"); err != nil || p.Trusted || p.Menu {
		t.Errorf("player after its key was dropped %+v %v", p, err)
	}
	if ins, _ := List(mg.Dir, mg.Store); ins[0].Trusted || ins[0].Signer != "" || ins[0].SignNote == "" {
		t.Errorf("list after its key was dropped %+v", ins)
	}
}

func signedSetup(t *testing.T, src string) (*Host, *Manager, *memLog) {
	t.Helper()
	root := t.TempDir()
	log := &memLog{}
	mg := &Manager{Dir: filepath.Join(root, "plugins"), Store: OpenStore(filepath.Join(root, "plugins.json")), Log: log, By: BySettings}
	if _, err := mg.Install(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if _, err := mg.Enable("signed", nil); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Dir: mg.Dir, Store: mg.Store, CacheDir: cacheDir})
	t.Cleanup(func() { h.Close() })
	return h, mg, log
}

func TestSignUnknownKey(t *testing.T) {
	useTestKeys(t, time.Time{})
	src := signedSource(t)
	if err := Sign(src, testKey(t, "test-2"), time.Now()); err != nil {
		t.Fatal(err)
	}
	_, mg, log := signedSetup(t, src)
	if mg.Store.Trusted("signed") || log.count(EventRefused) != 0 {
		t.Error("a plugin signed by an unknown key is trusted, or was refused")
	}
	if f := log.last(EventInstall); f[FieldSigner] != nil {
		t.Errorf("plugin.install %v", f)
	}
	if ins, _ := List(mg.Dir, mg.Store); ins[0].SignNote == "" || ins[0].Signer != "" {
		t.Errorf("list %+v", ins)
	}
}

func TestSignBad(t *testing.T) {
	useTestKeys(t, time.Time{})
	src := signedSource(t)
	if err := Sign(src, testKey(t, "test-1"), time.Now()); err != nil {
		t.Fatal(err)
	}
	// A file changed after signing: it claims to be mdsh's and isn't.
	write(t, filepath.Join(src, PlayerFile), []byte(`steal()`))
	root := t.TempDir()
	log := &memLog{}
	mg := &Manager{Dir: filepath.Join(root, "plugins"), Store: OpenStore(filepath.Join(root, "plugins.json")), Log: log, By: ByCLI}
	_, err := mg.Install(context.Background(), src)
	var se *SignatureError
	if !errors.As(err, &se) {
		t.Fatalf("installed a badly signed plugin: %v", err)
	}
	if _, ok := mg.Store.Grant("signed"); ok {
		t.Error("a refused plugin has a grant")
	}
	if _, err := os.Stat(filepath.Join(mg.Dir, "signed")); err == nil {
		t.Error("a refused plugin is in the plugin folder")
	}
	if f := log.last(EventRefused); f[FieldPlugin] != "signed" || f["what"] != WhatSignature || f[FieldNote] == "" {
		t.Errorf("plugin.refused %v", f)
	}
	// A signature that isn't one.
	write(t, filepath.Join(src, SigFile), []byte("nonsense"))
	if _, err := mg.Install(context.Background(), src); !errors.As(err, &se) {
		t.Errorf("installed with a plugin.sig that doesn't parse: %v", err)
	}
}

func TestSignApprove(t *testing.T) {
	useTestKeys(t, time.Time{})
	src := signedSource(t)
	k := testKey(t, "test-1")
	if err := Sign(src, k, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, mg, log := signedSetup(t, src)
	if err := mg.Allow("signed", NeedJavaScript, true); err != nil {
		t.Fatal(err)
	}
	pdir := filepath.Join(mg.Dir, "signed")
	// Changed on disk: it stops loading, and approving it as it is
	// fails, since its signature no longer matches.
	write(t, filepath.Join(pdir, PlayerFile), []byte(`changed()`))
	if _, _, err := mg.Approve("signed"); err == nil {
		t.Fatal("approved a signed plugin whose signature no longer matches")
	}
	if f := log.last(EventRefused); f["what"] != WhatSignature {
		t.Errorf("plugin.refused %v", f)
	}
	if g, _ := mg.Store.Grant("signed"); g.Key != "test-1" || len(g.Allow) != 1 {
		t.Errorf("a refused approve changed the grant: %+v", g)
	}
	// Signed again, as a new release would be: approving verifies it,
	// and it is mdsh's again, granted nothing.
	if err := Sign(pdir, k, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mg.Approve("signed"); err != nil {
		t.Fatal(err)
	}
	if g, _ := mg.Store.Grant("signed"); g.Key != "test-1" || len(g.Allow) != 0 || !mg.Store.Trusted("signed") {
		t.Errorf("after approve %+v", g)
	}
	if f := log.last(EventInstall); f["by"] != ByApprove || f[FieldKey] != "test-1" {
		t.Errorf("plugin.install %v", f)
	}
	// Its signature taken away: approved as any other plugin.
	os.Remove(filepath.Join(pdir, SigFile))
	if _, _, err := mg.Approve("signed"); err != nil {
		t.Fatal(err)
	}
	if g, _ := mg.Store.Grant("signed"); g.Key != "" || g.Signer != "" || mg.Store.Trusted("signed") {
		t.Errorf("unsigned after approve %+v", g)
	}
}

func TestSignKeyRules(t *testing.T) {
	until := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	useTestKeys(t, until)
	src := signedSource(t)
	k := testKey(t, "test-1")
	if err := Sign(src, k, until.Add(time.Second)); err == nil || !strings.Contains(err.Error(), "stopped signing") {
		t.Errorf("signed with a key past its until: %v", err)
	}
	if err := Sign(src, k, until); err != nil {
		t.Error(err)
	}
	// Another key under a name mdsh carries.
	other := testKey(t, "test-2")
	other.ID = "test-1"
	if err := Sign(src, other, until); err == nil {
		t.Error("signed with a key that isn't the one mdsh carries by its name")
	}

	path := filepath.Join(t.TempDir(), "k")
	write(t, path, k.Marshal())
	if _, err := ReadPrivateKey(path); err == nil && runtime.GOOS != "windows" {
		t.Error("read a key file others can read")
	}
	os.Chmod(path, 0o600)
	if got, err := ReadPrivateKey(path); err != nil || got.ID != "test-1" || !got.Priv.Equal(k.Priv) {
		t.Errorf("%+v %v", got, err)
	}
}

func TestFingerprint(t *testing.T) {
	// What the shell in release-notes.yml makes of testdata/sign/test-1.pub:
	// base64 -d | openssl dgst -sha256 -binary | base64 | tr -d =
	src, err := os.ReadFile(filepath.Join("testdata", "sign", "test-1.pub"))
	if err != nil {
		t.Fatal(err)
	}
	k, err := ParsePublicKey(src)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := k.Fingerprint(), "SHA256:GBaiSMBAVm7TY5pVe7dmu4j3VLRfkqzzXfZJ3QZWGTE"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
