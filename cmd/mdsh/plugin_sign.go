package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/gdey/markdownshell/plugin"
	"github.com/gdey/markdownshell/termsafe"
)

// signCmd is mdsh plugin sign: sign a plugin, or make a key to sign
// with. See docs/plugins/octave.md, "Signing".
func signCmd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mdsh plugin sign", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyFile := fs.String("key", "", "the private key to sign with")
	newKey := fs.String("new-key", "", "make a key pair: the private key in this file, its public half in it .pub")
	id := fs.String("id", "", "with --new-key, the key's id: the month it was made, as 2026-12")
	// The folder may come before the flags.
	var dir string
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		dir, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if dir == "" && fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	if *newKey != "" {
		if dir != "" || *keyFile != "" {
			return errors.New("usage: mdsh plugin sign --new-key FILE --id ID")
		}
		return makeKey(*newKey, *id, stdout)
	}
	if dir == "" || *keyFile == "" {
		return errors.New("usage: mdsh plugin sign DIR --key FILE")
	}
	k, err := plugin.ReadPrivateKey(*keyFile)
	if err != nil {
		return err
	}
	if err := plugin.Sign(dir, k, time.Now()); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Signed %s with key %s: %s\n", dir, k.ID, filepath.Join(dir, plugin.SigFile))
	if !plugin.KnownKey(k.ID) {
		fmt.Fprintf(stdout, "This mdsh doesn't carry key %s, so it installs the plugin as any other.\n", k.ID)
	}
	return nil
}

// makeKey writes a new key pair to path and path.pub, refusing to
// write over either.
func makeKey(path, id string, stdout io.Writer) error {
	if id == "" {
		return errors.New("--new-key needs --id, the key's id: the month it was made, as 2026-12")
	}
	k, err := plugin.NewKey(id)
	if err != nil {
		return err
	}
	pub := path + ".pub"
	if _, err := os.Lstat(pub); err == nil {
		return fmt.Errorf("%s is already there", pub)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(k.Marshal()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(pub, k.MarshalPublic(), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Made key %s.\n  private:     %s (keep it secret: the repository's MDSH_PLUGIN_SIGNING_KEY)\n  public:      %s (copy it to plugin/keys/%s.pub)\n  fingerprint: %s (publish it: docs/plugins/signing.md)\n", id, path, pub, id, plugin.Fingerprint(k.Public()))
	return nil
}

// keysCmd is mdsh plugin keys: the keys this mdsh carries, or those in
// the .pub files named, with their fingerprints.
func keysCmd(files []string, stdout io.Writer) error {
	ks := plugin.Keys
	if len(files) > 0 {
		ks = nil
		for _, f := range files {
			src, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			k, err := plugin.ParsePublicKey(src)
			if err != nil {
				return fmt.Errorf("%s: %w", f, err)
			}
			ks = append(ks, k)
		}
	} else if len(ks) == 0 {
		fmt.Fprintln(stdout, "This mdsh carries no plugin signing keys.")
		return nil
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "KEY\tFINGERPRINT\tSIGNS UNTIL")
	for _, k := range ks {
		until := "-"
		if !k.Until.IsZero() {
			until = k.Until.Format(time.DateOnly)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", termsafe.Visible(k.ID), k.Fingerprint(), until)
	}
	return w.Flush()
}
