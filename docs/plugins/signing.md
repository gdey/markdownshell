# Signing plugins

Plugins from mdsh are signed with a key of mdsh's own, so mdsh can
tell them from any other installed plugin and give them what a plugin
it comes with gets. Each key's public half is a file in `plugin/keys`,
which mdsh embeds; the private half is the `MDSH_PLUGIN_SIGNING_KEY`
secret and nowhere else.

The design is [octave.md › Signing](octave.md#signing), and how a
plugin carries its signature is [writing.md › Signing](writing.md#signing).
Signing and notarizing the macOS app is something else:
[../signing.md](../signing.md).

## Making a key

To make the first key, or the next one:

```sh
mdsh plugin sign --new-key ./mdsh-plugin.key --id 2026-12   # prints its fingerprint
gh secret set MDSH_PLUGIN_SIGNING_KEY < ./mdsh-plugin.key
cp ./mdsh-plugin.key.pub plugin/keys/2026-12.pub   # and commit it
rm ./mdsh-plugin.key                               # or keep it offline
```

Then add the key's fingerprint to [Published keys](#published-keys)
in the same pull request. `mdsh plugin keys` prints the fingerprint of
every key an mdsh carries, and `mdsh plugin keys FILE.pub` that of a
key file; `mdsh plugin info NAME` prints the fingerprint of the key
that signed a plugin. A fingerprint is `SHA256:` and the unpadded
base64 of the SHA-256 of the 32-byte public key, as `ssh-keygen -l`
writes one; from a `.pub` file without mdsh:

```sh
sed -n 's/^public: *//p' 2026-12.pub | base64 -d | openssl dgst -sha256 -binary | base64 | tr -d =
```

mdsh carries every key in `plugin/keys`, so several can be live at
once, each with its own id; `plugin.sig` names the one that signed it.
`.github/CODEOWNERS` makes `@gdey` the owner of `plugin/keys/`: with
"Require review from Code Owners" on in main's branch protection, a
change to the keys can't merge without that review. Each release's
notes list the fingerprints of the keys it carries.

## Rotating and revoking

`mdsh plugin sign` refuses a key file others can read. To rotate, add
the new key's file in one release, sign plugin releases with it from
the release after, and add `until: YYYY-MM-DD` to the old file, after
which `mdsh plugin sign` refuses the old key; plugins it signed keep
verifying. To revoke a lost or leaked key, delete its file: every
plugin it signed keeps running as any other plugin. See
`plugin/keys/README.md`.

## Published keys

The keys mdsh vouches for plugins with. A release's notes list the same
fingerprints; if the two ever differ, don't trust that release's
plugins.

| Key | Fingerprint | Added | Signs until |
|---|---|---|---|
| `2026-12` | `SHA256:FKK2hs8tadFIq1L8nxNYsm4LEylaa1uU45EzAMMYFXo`<br>hex `14a2b686cf2d69d148ab52fc9f1358b26e0b13295a6b5b94e3913300c318157a` | 2026-12-08 | |

The hex form is the same SHA-256, as `sha256sum` prints it:
`sed -n 's/^public: *//p' 2026-12.pub | base64 -d | sha256sum`.
