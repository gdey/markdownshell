package plugin

import (
	"crypto/ed25519"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"
)

// keyFiles are the public keys mdsh vouches for plugins with, one to a
// *.pub file in keys/: adding, rotating or revoking a key is adding,
// changing or deleting a file there, never code. See keys/README.md.
//
//go:embed keys
var keyFiles embed.FS

// Keys are the keys in keys/. A plugin signed by one is mdsh's, and
// Trusted, as a bundled plugin is.
var Keys = mustLoadKeys(keyFiles, "keys")

const pubHeader = "mdsh-plugin-pubkey v1"

func mustLoadKeys(fsys fs.FS, dir string) []Key {
	ks, err := LoadKeys(fsys, dir)
	if err != nil {
		panic("plugin/keys: " + err.Error())
	}
	return ks
}

// LoadKeys reads each *.pub file in dir of fsys as a Key.
func LoadKeys(fsys fs.FS, dir string) ([]Key, error) {
	es, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var ks []Key
	for _, e := range es {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".pub") {
			continue
		}
		src, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		k, err := ParsePublicKey(src)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		for _, o := range ks {
			if o.ID == k.ID {
				return nil, fmt.Errorf("%s: key %s is in two files", e.Name(), k.ID)
			}
		}
		ks = append(ks, k)
	}
	return ks, nil
}

// ParsePublicKey reads a .pub file.
func ParsePublicKey(src []byte) (Key, error) {
	var k Key
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(src), "\r\n", "\n")), "\n")
	if len(lines) == 0 || lines[0] != pubHeader {
		return k, fmt.Errorf("doesn't start %q", pubHeader)
	}
	for _, l := range lines[1:] {
		name, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(name) {
		case "key":
			k.ID = v
		case "public":
			pub, err := base64.StdEncoding.DecodeString(v)
			if err != nil || len(pub) != ed25519.PublicKeySize {
				return k, errors.New("public isn't an Ed25519 public key in base64")
			}
			k.Public = pub
		case "until":
			t, err := time.Parse(time.DateOnly, v)
			if err != nil {
				return k, fmt.Errorf("until: %w", err)
			}
			// The whole of that day.
			k.Until = t.Add(24*time.Hour - time.Nanosecond)
		}
	}
	if k.ID == "" || k.Public == nil {
		return k, errors.New("needs a key and a public")
	}
	return k, nil
}

// Fingerprint is how a public key is named where people compare it by
// eye, as in docs/plugins/signing.md and release notes: "SHA256:" and the
// unpadded base64 of the SHA-256 of its 32 bytes, as ssh-keygen -l
// names keys.
func Fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// Fingerprint is k's, as Fingerprint makes it.
func (k Key) Fingerprint() string { return Fingerprint(k.Public) }

// MarshalPublic writes k's public half as a .pub file.
func (k PrivateKey) MarshalPublic() []byte {
	return []byte(pubHeader + "\nkey: " + k.ID + "\npublic: " + base64.StdEncoding.EncodeToString(k.Public()) + "\n")
}
