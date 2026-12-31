# mdsh plan

The roadmap for mdsh. [spec.md](spec.md) says how mdsh works; this file
says what gets built in which order and what is still open.

## Milestones

| Milestone | Scope | Status |
| --- | --- | --- |
| v1: library and CLI | Parse, run and render `sh` blocks; `mdsh run` | Released as v1.0.0 |
| v2: interactive mode | `mdsh -i`: a TUI that runs blocks as you go | Released in v1.1.0 |
| GUI | Desktop or web front end on the same library | Desktop app `mdsh-gui` released in v1.2.0 |
| v1.3: polish | Settings with the changelog, a Welcome template, icons and motion, the site led by the app; see [release/v1.3.md](release/v1.3.md) | Planned |
| MCP server | Let an assistant attach to a running session: read blocks, outputs and the live env, run blocks, answer questions | Designed in [mcp/design.md](mcp/design.md), not built; the release after 1.8 |
| Diagnosis | Ask a model about a failed block, with a redacted bundle the user previews | Designed in [diagnose.md](diagnose.md), not built; after the MCP server |

## v1: library and CLI

Goal: a markdown file with `sh` blocks runs end to end from the command
line, and its output can be printed or written back into the file.

Done:

- [x] `doc`: byte-exact fence scanner, Pandoc-style attributes, YAML
      front matter under `mdsh:`, shebang line, output fences and regions.
- [x] `env`: one long-lived shell per env, stacked sub-envs, `share=`
      filtering, markdown helper functions.
- [x] `run`: run every `sh` block in order, `skip`, `on_error`,
      `timeout=`, `--only`, `confirm`, events for front ends.
- [x] `render`: printed and write-back markdown, `--hide-code`,
      `--hide-output`, prose-only mode.
- [x] CLI: `-w`, `-o`, `--color`/`--no-color`/`NO_COLOR`, `--yes`, stdin,
      `#!/usr/bin/env mdsh`, bash and zsh completions.
- [x] Images: `out=image` for image bytes, `out=screenshot` for text drawn
      as SVG or PNG, `embed=inline`.
- [x] Placeholders: `{{#block/env(VAR)}}` and `{{$VAR}}` in prose, with
      the last value stored on write-back.
- [x] Conditions: `run=`, `show=`, `show-output=`, `show-stderr=` and
      `mdsh:if` sections.
- [x] Block facts: `{{$?}}`/`{{$err?}}`, `{{$ran?}}` and their
      `{{#block/...}}` forms.
- [x] Docs: spec, README literate example, `examples/`, CHANGELOG.
- [x] CI on Linux and macOS with `go vet` and `go test -race`.
- [x] `zsh` blocks, include blocks, `--no-run`, `--step`, `--pdf`, and
      `...`/`-NAME` in `env.share`.

Done before tagging v1.0.0:

- [x] Merge the first PR.
- [x] Run a few real-world files through it and fix what breaks
      (`examples/runbooks`, run by `TestRunbooks`).
- [x] Fences nested in lists or block quotes.
- [x] Release builds (goreleaser) and install instructions.

## v2: interactive mode

Goal: `mdsh -i doc.md` opens a TUI (Bubble Tea) on the same `run` engine.

- [x] `run.Session`: run one block at a time, keeping envs alive.
- [x] Pick a block; it runs in its env and its output appears under it
      and is saved to the file.
- [x] Re-running a block replaces its output.
- [x] `confirm` blocks and step mode ask inside the TUI instead of on
      `/dev/tty`.
- [x] Include blocks shown with `number_on` line numbers.
- [x] Blocks typed at the prompt are appended to the document as `sh` blocks.
- [x] Placeholders in prose show their values, and `out=markdown` output
      is drawn as markdown.
- [x] `tty` blocks and taped blocks get the terminal while they run.
- [x] `e` edits a whole block, attributes included, in `$EDITOR`.
- [x] Images: half-block previews inline, and full size with kitty, iTerm2
      or sixel on `v`.

## GUI

A desktop or web front end on the same library, consuming the same run
events as the CLI and TUI. Not designed yet.

## Open questions

- Should vars ever flow up from a sub-env (`export=`)? Dropped for v1.
- Other block languages (bash, python) through the same runner interface.
- Running a document from a URL, as an auditable replacement for
  `curl | sh` install scripts: see [docs/install/design.md](install/design.md)
  (design, Nov 2, 2026; after v1.3; not built).
- HTTP request blocks with checks on the response: see
  [docs/http/design.md](http/design.md) (design, Nov 13, 2026; not built).
- Phone, tablet and TV front ends that pair with a shared runbook by QR
  code over a tailcat tunnel, with presence, locks and declared port
  forwards: see [docs/mobile/design.md](mobile/design.md) (design,
  Nov 18, 2026; after the sharing design; not built).
