# Capsula

A terminal UI for managing `~/.ssh/config`. Go 1.26, Bubble Tea v1, huh v1,
`kevinburke/ssh_config` for parsing. Module `github.com/adriandeleon/Capsula`,
binary `capsula`.

## Commands

- Run: `go run ./cmd/capsula` (add `-config testdata/whatever` to avoid touching
  your real config). A relative `Include` in that file still resolves against
  your real `~/.ssh`, as `ssh -F` does; run with `HOME=$(mktemp -d)` to keep
  it away from your real files.
- Build: `make build` ⇒ `./capsula`
- Test: `make test`; `make race` (the probe package fans out a goroutine per
  host); `make lint` = `gofmt -l .` + `go vet ./...`. `cmd/capsula` drives the
  real program in a pseudo-terminal (Linux and macOS); `-short` skips it.

Run `make lint` and `make test` before proposing a change. Both are fast.

## The one rule everything else serves

**A `~/.ssh/config` is hand-written, and Capsula must give back byte for byte
everything the user did not explicitly ask to change.** A tool that reformats
this file is a tool people uninstall, and a tool that mangles it can lock
someone out of every host they have.

`TestRoundTrip` in `internal/sshconf` is the load-bearing test. If it ever
fails, stop and fix that before anything else.

## Architecture

```
cmd/capsula        flags, load, hand off to the UI
internal/sshconf   parse, edit, write. The only package that touches ssh_config
internal/effective  "ssh -G" wrapper — resolved configuration
internal/keys      IdentityFile inspection, permission audit and repair
internal/probe     bounded-concurrency reachability
internal/ui        Bubble Tea models
```

### Two representations, deliberately

The parse tree in `sshconf` is for **editing**. `ssh -G` is for **truth**.

Do not add precedence logic to `sshconf` — no "what port does this host really
use". Resolution in ssh_config is subtle (first value wins per keyword, `Match`
blocks evaluate in order and can run commands, `Include` splices inline, tokens
expand late) and reimplementing it produces confident wrong answers. Ask ssh.

### Writing is byte-splicing, not rendering

`File` keeps the lines it loaded plus a `spans` table, one `[start, end)` line
range per block, index-aligned with `cfg.Hosts`. Writing joins the lines. An
edit re-renders only the block that changed and splices it in via
`File.splice`, shifting later spans.

The invariant that makes this safe: **within a block, node *k* corresponds to
exactly one raw line** — the line after the header for *k*=0, and so on.
`checkAlignment` verifies it at load; a file that fails becomes read-only
(`File.Editable()` false) rather than being spliced against the wrong lines.
If you change how blocks are split or parsed, keep that invariant or the check
will start failing files it should accept.

Moving a block (`Block.Move`, `internal/sshconf/move.go`) is the one edit
that is not a splice of one span: it rearranges whole lines (a host plus the
first-column comments directly above it; blank lines stay in place) and then
re-reads the file with `decode`, keeping the result only if it aligns and the
headers come back in the new order. → `TestMoveUpAndBackIsExact`, which
moves every host of every fixture up and back and expects the same bytes.

## Traps that have already bitten, with the tests that pin them

**`ssh_config` cannot be used to write.** `Config.String()` collapses tab
indentation to a single space (`leadingSpace` is a *column count* re-emitted as
spaces) and rewrites `Key=Value` as `Key = Value` (`hasEquals` is a bool).
Never reach for `cfg.String()` as a shortcut.

**`kv.Value = x` is a silent no-op.** `KV.String()` prefers an unexported
`rawValue`, which the parser populates for *every* line. Assigning to the public
`Value` field compiles, runs, reports success and writes the old value. This is
why edits go through render-then-reparse. → `TestUpdateActuallyWritesTheNewValue`

**Hand-built `&ssh_config.KV{}` is written unindented**, since `leadingSpace` is
unexported with no setter. New content is rendered as text and re-parsed so the
library's own lexer fills in the private fields.

**`ssh_config` resolves `Include` while it parses**, against the real
`~/.ssh`, splitting arguments on single spaces, so `Include a.conf # note`
failed the whole load. `decode` (`internal/sshconf/include.go`) turns Include
lines into comments before the library sees them and swaps in its own
`includeNode`; Capsula follows includes itself. Never call
`ssh_config.DecodeBytes` directly. → `TestIncludeVariantsLoad`,
`TestDecodeNeverResolvesIncludes`

**`ssh_config` miscounts lines**: it emits an extra node for every CRLF
ending and none for a whitespace-only last line without a newline, which used
to make such files read-only. `decode` hands it LF-only, terminated text;
Capsula's own lines keep their bytes. → `TestCRLFFilesAreEditable`,
`TestUnusualLineShapesAreEditable`

**`ssh_config` ends a value at any `#`**, but ssh starts a comment only at a
`#` that begins a word outside quotes, and the four `*Command` keywords take
the whole rest of the line. `decode` swaps every `KV` for a `kvNode` lexed by
`lexDirective` (`internal/sshconf/lex.go`); read keyword nodes through
`keyword()`, never `KV.Value`. Edits are re-read with the same lexer and
refused unless every param reads back exactly. → `TestLexDirective`,
`TestEditingAHashValueKeepsIt`, `TestRejectsValuesSshWouldReadDifferently`

**An edit must be committed into `f.lines` immediately.** An earlier design kept
rendered text in a side map; that works exactly once, because the second edit
indexes the new node list against the old lines.
→ `TestRepeatedEditsOfTheSameBlock`

**`return m, action(&m)` is undefined behaviour** when `action` mutates `m`. Go
does not specify the order between a plain operand and a call. Call first, then
return. → `TestDeleteAsksFirstThenRemoves`

**huh forms are message-driven.** Enter returns *commands*; the field advance
happens when the resulting messages are fed back. A test that calls `Update` and
discards commands leaves the form on field one, concatenating everything into
it — which looks exactly like an app bug. Use `pump`/`sendKey`/`typeText` from
`internal/ui/pump_test.go`. It recognises command batches *structurally*,
because `tea.Batch` yields an exported `BatchMsg` but `tea.Sequence` does not.

**Widgets do not truncate to the width you give them.** `bubbles/list` renders
its help footer at natural width regardless of `SetSize`, which overflows the
pane and wraps every row below it. Anything rendered must be truncated
explicitly. → `TestFrameNeverExceedsTerminalWidth`, which covers list, confirm,
form and empty modes.

**The ssh handoff is only visible in a real terminal.** `tea.ExecProcess` has
to give ssh a cooked terminal and its keystrokes, survive Ctrl-C while ssh
connects, and restore the terminal afterwards. Bubble Tea's own signal handler
cannot be trusted with the Ctrl-C: it checks "ignore signals during exec" when
its goroutine gets round to the signal, after ssh may have died and the flag
been cleared, so `main` uses `tea.WithoutSignalHandler()` and `handleSignals`.
`cmd/capsula/handoff_test.go` runs the test binary as capsula, through
`TestMain`, in a pseudo-terminal, with a shell script as ssh. Under `-race` it
skips the resize step, because Bubble Tea v1.3.10 races on `ttyOutput` between
`checkResize` and `RestoreTerminal`. CI runs the package once more without
`-race`. The harness has its own traps, all of which showed up only under
load: the slave fd is owned by its `*os.File` (closing the number by hand too
lets the finalizer close a parallel test's pty later), the master is closed
only after its reader stops, termios is read through a fresh open because
macOS revokes descriptors when the session leader exits, and the baseline is
taken before capsula starts. Stress it with busy CPUs (`yes >/dev/null` per
core, `-count=25`) after touching it. → `TestHandoffGivesSshTheTerminalAndTakesItBack`,
`TestCtrlCDuringSshKillsOnlySsh`

**Driving the form through the pty needs one step per key.** Bubble Tea v1
reads several printable keys arriving together as one key (`"jje"` matches
no binding), and huh moves between fields by command, so a key sent before
the move is drawn lands in the field being left. `cmd/capsula/editing_test.go`
uses `step(keys, want)`: send, then wait for `want` (the focused field's
`┃ Title`, a status line) to be drawn once more than before. `want` must be
drawn only once the key has taken effect: a list row shares its screen line
with the detail pane, and a late `ssh -G` answer reprints it with no key
pressed, so waiting for a row's text after `j` returned early about once in
300 runs under load and the next key merged with the `j`. Wait for
`selected(desc)` instead.
→ `TestEditThroughTheTerminal`, `TestAddThenDeleteThroughTheTerminal`

## Conventions

- **All I/O lives in a `tea.Cmd`. `Update` stays a pure function of
  `(model, message)`.** That is what makes the interface testable without a TTY
  and keeps a slow subprocess off the render path. Never call `exec`, `os.Stat`
  or a network dial from `Update`.
- **A `tea.Cmd` never touches the `Set`.** Commands run on their own
  goroutines while `View` reads the model. Copy out what the command needs in
  `Update` (`Set.Snapshot`) and apply the result when its message comes back
  (`Set.MarkSaved`). `make race` catches this only when a read happens to
  overlap, so do not rely on it.
- **Report uncertainty as uncertainty.** A `ProxyJump` host is unanswerable, not
  down. A chmod that may have failed is re-audited, not assumed. A confident
  wrong answer about someone's production infrastructure costs more than a blank.
- **Prefer a pure function plus a unit test** over logic embedded in a model.
  `MergeParams`, `blockSpans`, `Audit`, `InlineDiff`-style helpers all exist so
  the interesting decisions can be tested without a terminal.
- **New keywords in the edit form** go in `managedKeys` (`internal/ui/form.go`).
  Everything not listed there is preserved untouched by `sshconf.MergeParams`;
  never rebuild a block from form fields alone. → `TestEditThroughFormKeepsUnmanagedKeywords`
  The defaults form (`g`) has its own list, `defaultKeys`: keywords before the
  first `Host` win over every host, so it never offers `HostName` or
  `ProxyJump`. → `TestDefaultsFormEditsTheTopOfTheFile`
- **Fixtures should be ugly.** `internal/sshconf/testdata` deliberately contains
  tab indentation, `=` separators, inline comments after a `Host` line, negated
  patterns, quoted values, CRLF and a missing trailing newline. Add to them when
  touching the parser or writer.
- Keep the docs current in the same change: `CHANGELOG.md` for behaviour,
  `README.md` for anything user-facing, `NOTICE` when dependencies change
  (regeneration command is at the bottom of that file).

## Safety properties not to regress

- Saves are atomic (temp file in the same directory, `fsync`, rename) with the
  previous contents kept at `<file>.capsula.bak`.
- The config is written `0600`; `~/.ssh` is created `0700`.
- Values containing newlines are rejected — one would splice arbitrary
  directives into the file, and values get pasted from elsewhere.
- `Match` blocks are shown but never rewritten.
- A new host is offered only files ssh reads for every connection
  (`Set.AddTargets`): the root and files included from the top of such a
  file, never from inside a `Host` or `Match` block.
- Block order is never sorted; order is meaning. A host moves only when the
  user presses `K`/`J`, one place at a time, never past a `Match`, across
  files, or with an `Include` in either block.
- Capsula never chmods on its own initiative; it warns and offers.

## Git

Do not commit, push or merge unless asked. When asked, end commit messages with:

```
Co-Authored-By: Claude Opus 5 <noreply@anthropic.com>
```
