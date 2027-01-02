package plugin

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// SigFile is a signed plugin's signature, beside its manifest. It is
// hashed with the plugin's other files, so a changed signature is a
// changed plugin, but it is not part of what it signs.
const SigFile = "plugin.sig"

// SignerMdsh is the signer of a plugin signed by a key mdsh carries.
const SignerMdsh = "mdsh"

// The fields plugin.install gains for a signed plugin, and the what of
// a plugin.refused for a signature that didn't verify.
const (
	FieldSigner   = "signer"
	FieldKey      = "key"
	WhatSignature = "signature"
)

const (
	sigHeader = "mdsh-plugin-signature v1"
	keyHeader = "mdsh-plugin-key v1"
)

// Key is a public key mdsh vouches for plugins with.
type Key struct {
	// ID names it in plugin.sig, so keys can rotate: the month it was
	// made, as 2026-12.
	ID     string
	Public ed25519.PublicKey
	// Until is the end of the day plugin releases stop being signed
	// with it; zero for none. A plugin it signed still verifies after:
	// a key is revoked by deleting its file from keys/.
	Until time.Time
}

// keys are the keys mdsh vouches for plugins with: Keys, or a test's.
var keys = Keys

// key returns the key mdsh carries named id.
func key(id string) (Key, bool) {
	i := slices.IndexFunc(keys, func(k Key) bool { return k.ID == id })
	if i < 0 {
		return Key{}, false
	}
	return keys[i], true
}

// KnownKey reports whether mdsh carries the key named id.
func KnownKey(id string) bool {
	_, ok := key(id)
	return ok
}

// SignedText is what a plugin's signature signs: its name, its version,
// then each of its files but plugin.sig as "path sha256", sorted by
// path, one to a line.
func SignedText(name, version string, hashes map[string]string) []byte {
	var b bytes.Buffer
	b.WriteString(name + "\n" + version + "\n")
	for _, p := range slices.Sorted(maps.Keys(hashes)) {
		if p == SigFile {
			continue
		}
		b.WriteString(p + " " + hashes[p] + "\n")
	}
	return b.Bytes()
}

// Signature is a plugin.sig.
type Signature struct {
	Key string
	Sig []byte
}

// ParseSignature reads a plugin.sig.
func ParseSignature(src []byte) (Signature, error) {
	var s Signature
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n"), "\n")
	if len(lines) == 0 || lines[0] != sigHeader {
		return s, fmt.Errorf("%s doesn't start %q", SigFile, sigHeader)
	}
	for _, l := range lines[1:] {
		k, v, ok := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		switch {
		case !ok:
			return s, fmt.Errorf("%s: %q isn't key: value", SigFile, l)
		case k == "key":
			s.Key = v
		case k == "sig":
			sig, err := base64.StdEncoding.DecodeString(v)
			if err != nil || len(sig) != ed25519.SignatureSize {
				return s, fmt.Errorf("%s: sig isn't an Ed25519 signature in base64", SigFile)
			}
			s.Sig = sig
		}
	}
	if s.Key == "" || s.Sig == nil {
		return s, fmt.Errorf("%s needs a key and a sig", SigFile)
	}
	return s, nil
}

// Marshal writes s as a plugin.sig.
func (s Signature) Marshal() []byte {
	return []byte(sigHeader + "\nkey: " + s.Key + "\nsig: " + base64.StdEncoding.EncodeToString(s.Sig) + "\n")
}

// ErrUnknownKey is a plugin.sig by a key this mdsh doesn't carry: the
// plugin is installed as any other.
var ErrUnknownKey = errors.New("signed by a key this mdsh doesn't know: update mdsh to have it treated as mdsh's")

// SignatureError is a plugin.sig that doesn't verify: a plugin that
// claims to be mdsh's and isn't. It is refused.
type SignatureError struct {
	Plugin string
	Err    error
}

func (e *SignatureError) Error() string {
	return fmt.Sprintf("%s claims to be signed by mdsh and isn't: %v", e.Plugin, e.Err)
}

func (e *SignatureError) Unwrap() error { return e.Err }

// CheckSignature verifies the plugin.sig in dir, if there is one, over
// name, version and hashes, its files as hashed. It returns the id of
// the key that signed it, or "" with no error for a plugin with no
// plugin.sig, or ErrUnknownKey. A plugin.sig that doesn't verify is a
// *SignatureError.
func CheckSignature(dir, name, version string, hashes map[string]string) (string, error) {
	if hashes[SigFile] == "" {
		return "", nil
	}
	src, err := os.ReadFile(filepath.Join(dir, SigFile))
	if err != nil {
		return "", &SignatureError{name, err}
	}
	if hashOf(src) != hashes[SigFile] {
		return "", &SignatureError{name, fmt.Errorf("%s changed as it was read", SigFile)}
	}
	s, err := ParseSignature(src)
	if err != nil {
		return "", &SignatureError{name, err}
	}
	k, ok := key(s.Key)
	if !ok {
		return "", fmt.Errorf("%s: key %s: %w", name, s.Key, ErrUnknownKey)
	}
	if !ed25519.Verify(k.Public, SignedText(name, version, hashes), s.Sig) {
		return "", &SignatureError{name, fmt.Errorf("its signature by key %s doesn't match its files", s.Key)}
	}
	return s.Key, nil
}

// PrivateKey is a signing key as mdsh plugin sign reads it.
type PrivateKey struct {
	ID   string
	Priv ed25519.PrivateKey
}

// NewKey makes a key pair named id.
func NewKey(id string) (PrivateKey, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	return PrivateKey{ID: id, Priv: priv}, err
}

// Marshal writes k as a key file.
func (k PrivateKey) Marshal() []byte {
	return []byte(keyHeader + "\nkey: " + k.ID + "\nseed: " + base64.StdEncoding.EncodeToString(k.Priv.Seed()) + "\n")
}

// Public is k's public half, as Keys holds it.
func (k PrivateKey) Public() ed25519.PublicKey { return k.Priv.Public().(ed25519.PublicKey) }

// ParsePrivateKey reads a key file.
func ParsePrivateKey(src []byte) (PrivateKey, error) {
	var k PrivateKey
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(src), "\r\n", "\n")), "\n")
	if len(lines) == 0 || lines[0] != keyHeader {
		return k, fmt.Errorf("not a key file: it doesn't start %q", keyHeader)
	}
	for _, l := range lines[1:] {
		name, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		switch name {
		case "key":
			k.ID = v
		case "seed":
			seed, err := base64.StdEncoding.DecodeString(v)
			if err != nil || len(seed) != ed25519.SeedSize {
				return k, errors.New("the key file's seed isn't an Ed25519 seed in base64")
			}
			k.Priv = ed25519.NewKeyFromSeed(seed)
		}
	}
	if k.ID == "" || k.Priv == nil {
		return k, errors.New("the key file needs a key and a seed")
	}
	return k, nil
}

// ReadPrivateKey reads the key file at path, refusing one others can
// read.
func ReadPrivateKey(path string) (PrivateKey, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return PrivateKey{}, err
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return PrivateKey{}, fmt.Errorf("%s can be read by others (%v): chmod 600 it", path, fi.Mode().Perm())
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return PrivateKey{}, err
	}
	return ParsePrivateKey(src)
}

// Sign writes the plugin.sig of the plugin in dir with k. A key mdsh
// carries past its Until is refused: releases have moved to the next.
func Sign(dir string, k PrivateKey, now time.Time) error {
	if known, ok := key(k.ID); ok {
		if !known.Public.Equal(k.Public()) {
			return fmt.Errorf("key %s isn't the key mdsh carries by that name", k.ID)
		}
		if !known.Until.IsZero() && now.After(known.Until) {
			return fmt.Errorf("key %s stopped signing on %s: sign with a newer key", k.ID, known.Until.Format(time.DateOnly))
		}
	}
	src, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return err
	}
	m, err := ParseManifest(src)
	if err != nil {
		return err
	}
	hashes, err := Hash(dir)
	if err != nil {
		return err
	}
	s := Signature{Key: k.ID, Sig: ed25519.Sign(k.Priv, SignedText(m.Name, m.Version, hashes))}
	return os.WriteFile(filepath.Join(dir, SigFile), s.Marshal(), 0o644)
}
