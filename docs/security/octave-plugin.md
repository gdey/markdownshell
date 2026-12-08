# The octave plugin and its release: security review

Scope: phase 4 of [octave.md](../plugins/octave.md): `plugins/octave`
(the plugin), `.github/workflows/plugin-octave.yml` (its build, signing
and release), the change in `run` that lets an enabled plugin run
`octave` blocks in a build that also has the native interpreter, and
the guard added to `tap.yml`. The run class, the `run` grant, the
sandbox and signing were reviewed as they were designed and built
(phases 2 and 3) and are not re-reviewed; what this phase leans on from
them is listed under "Relies on".

Threat model as in `SECURITY.md`, with two parties this phase adds:
whoever can **push a tag** to the repository, and whoever can **change
the workflow or the plugin's code** in a pull request. The question for
both is whether they can get mdsh's signature on something that wasn't
reviewed into main, or get at the signing key.

## Findings

1. **A tag on any commit would have been signed.** As first written,
   the workflow signed whatever commit an `octave-v*` tag pointed at.
   Anyone with push access could tag a commit on a branch that never
   merged and get a release signed by mdsh, which mdsh then trusts with
   `secret` inputs. *Fixed in this PR:* the workflow checks out main's
   history and refuses a tag whose commit isn't an ancestor of
   `origin/main`, before the key is touched.
2. **A plugin release would have triggered the Homebrew tap.**
   `tap.yml` runs on every published release and expects a `vX.Y.Z`
   tag. A release made with the workflow's `GITHUB_TOKEN` doesn't
   trigger it, but one published by hand would, and would fail on the
   tag check. *Fixed in this PR:* the tap job runs on a release event
   only for a `v` tag. The plugin's release is also made with
   `--latest=false`, so "latest" stays mdsh's own release.

## Checked, no finding

- **The key is reachable only from a tag push.** `pull_request` runs,
  including a fork's, get no secrets; the sign step runs only for a
  tag, after the tag and main checks. The key is written with `umask
  077` (mdsh refuses a key file others can read), removed by a `trap`
  when the step ends, and never echoed; `mdsh plugin sign` prints only
  the key id. A signing step that used a key this mdsh doesn't carry
  fails the job rather than publishing an unsigned release as if
  signed, and the job then installs the tarball into an empty
  configuration and requires `mdsh plugin info` to say "signed by
  mdsh".
- **What runs with the key.** The steps before signing run the
  repository's own code from the tagged commit (`go test`, `package.sh`,
  `go build ./cmd/mdsh`), which finding 1 limits to reviewed code. The
  actions are pinned by commit hash, as in the other workflows. Go
  modules come from `plugins/octave/vendor` (the build uses
  `-mod=vendor`, and the job fails if `go mod vendor` changes it), so no
  module is fetched at build time.
- **Reproducible.** `package.sh` builds with the Go release `go.mod`
  names, `-trimpath` and no build ID: two builds in different folders
  give the same `run.wasm` (checked: `fcf1ccc3…`). The tarball is packed
  sorted, owner-less, with the commit's time, and gzipped without a
  name or time, so anyone can rebuild a release from its tag and compare
  the `.sha256`, and the signature covers the files' hashes regardless.
- **Version and file names.** The version comes from `plugin.toml`,
  must be a plain `X.Y.Z[-pre]`, and must equal the tag; it reaches the
  shell only through `env`, never spliced into a script.
- **Native and plugin, side by side.** A plugin enabled for `octave`
  wins over the built-in interpreter. Enabling is a Settings or `mdsh
  plugin enable` action by the user, never the document's; the plugin
  still runs nothing until `run` is allowed, and until then the block
  fails closed rather than falling back to the native interpreter,
  so a plugin the user enabled is never silently bypassed either.
- **What the plugin is given.** The same as the native interpreter:
  the body, the environment `env.share` lets through with the `MDSH_`
  names, the inputs' values (a `secret` one only when it is signed by
  mdsh), and the names prose reads. It answers with text, figures as
  bytes and variable values; mdsh writes figures under the document's
  `.assets` itself. The plugin has no WASI filesystem, network or
  arguments, and goctave refuses files and processes on its own.
- **Output limits.** goctave caps a block's printed output at 4 MiB; the
  plugin streams at most 1 MiB of it, in lines well under
  `MaxStreamLine`, so streamed and final output together stay under
  `MaxRunOutput` and a chatty block doesn't fault the process.

## Relies on

The `run` grant and fail-closed rule, the hash pinning that drops
`Signer` when a file changes, the run child's sandbox (no preopens, an
environment of only `GOMEMLIMIT`, 1 GiB of pages, a fixed wall clock)
and its kill at `timeout=` plus 5 s, from phase 3; signature
verification and the `Trusted` gate, from phase 2.

## Follow-up

Putting `MDSH_PLUGIN_SIGNING_KEY` in a GitHub environment with a
required reviewer (Settings › Environments) and naming that environment
on the job would make every signing wait for an approval, so a leaked
push credential alone couldn't sign. It is a repository setting, not
something this PR can make.
