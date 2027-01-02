# Plugin signing keys

Each `*.pub` file here is a public key mdsh vouches for plugins with,
embedded into mdsh when it is built. A plugin signed by one is mdsh's
(`plugin.Store.Trusted`), as a bundled plugin is. See
docs/plugins/signing.md, and the design in docs/plugins/octave.md,
"Signing".

- **Add a key**: `mdsh plugin sign --new-key FILE --id YYYY-MM` writes
  the private key to `FILE` and its public half to `FILE.pub`, and
  prints its fingerprint. Put the private key in the repository's
  `MDSH_PLUGIN_SIGNING_KEY` secret and nowhere else; copy `FILE.pub`
  here as `YYYY-MM.pub`, and add its fingerprint to docs/plugins/signing.md,
  "Published keys". Several keys can be here at once, each with its own
  id. A change here needs the code owner's review (`.github/CODEOWNERS`).
- **Rotate**: add the new key in one release, sign plugin releases with
  it from the release after, and add `until: YYYY-MM-DD` to the old
  key's file: `mdsh plugin sign` refuses it after that day. Plugins it
  signed keep verifying.
- **Revoke** a lost or leaked key: delete its file. Every plugin it
  signed keeps running as any other installed plugin, and loses what a
  plugin from mdsh is given.

A file is:

```
mdsh-plugin-pubkey v1
key: 2026-12
public: <base64 of the 32-byte Ed25519 public key>
until: 2027-12-31          optional
```
