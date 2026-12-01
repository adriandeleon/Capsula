# Evaluation: rewriting Capsula in Java 25 + picocli + GraalVM Native Image

Date: 2026-11-29 · Baseline: `master` at `050a8f3` (0.1.0)
Updated: 2026-12-01, after the Go fixes the spike prompted (PRs #1–#7),
and with spike steps 2 (TUI skeleton) and 3 (ssh handoff)

## TL;DR

**It's feasible. It isn't free, and it mostly isn't an upgrade.** Of the five
packages, four port cleanly to Java 25. The UI layer is where the cost goes,
because picocli only parses arguments: it does not draw a terminal UI. The
interface needs a separate library (TamboUI is the realistic choice), and the
widgets Capsula gets for free from bubbles/huh have to be rebuilt or adapted.
The release pipeline regresses on several points: no cross-compilation, bigger
binaries, a glibc dependency unless you build against musl, and an uncertain
vendor future for Native Image.

Rough effort for full parity: **5–7 person-weeks** for one developer who knows
both languages. Recommendation: make the decision with a **one-week spike**
with explicit exit criteria (below), not as a rewrite plan.

**Update, 2026-12-01.** Spike step 1 passed, and its differential test found
eight bugs in the Go version. All eight are now fixed in Go, mostly by making
Go lex lines the way OpenSSH does, and three follow-ups were fixed along the
way. That took three days (2026-11-29 to 12-01), where this document first
guessed 1–2 weeks. Go and the Java spike now agree on every generated case,
so "a parser you own" is no longer a reason to rewrite. What remains is
whether Java is the language you want to work in, and the three risks steps
2–4 exist to test (UI, ssh handoff, native release). Steps 2 and 3 have since
passed on Linux (results below); step 4, the native release, is untried.

## What exists today

| package | non-test LOC | what it does | external deps |
|---|---:|---|---|
| `cmd/capsula` | 60 | 3 flags, load, start UI | `flag` |
| `internal/sshconf` | ~1,620 | lex, byte-splice edit, atomic save, Include | `kevinburke/ssh_config` (block structure only, since #2/#3) |
| `internal/effective` | 124 | `ssh -G` subprocess + parse | — |
| `internal/keys` | 173 | IdentityFile stat, permission audit/fix | — |
| `internal/probe` | 143 | bounded-concurrency TCP dial | — |
| `internal/ui` | ~1,100 | Bubble Tea model, list, form, confirm, exec ssh | bubbletea, bubbles/list, huh, lipgloss |
| **total** | **~3,220** | + ~2,470 LOC of tests | |

Release: goreleaser builds a static binary (`CGO_ENABLED=0`) for
linux/darwin × amd64/arm64 **from a single runner**, plus .deb, .rpm and a
Homebrew cask.

## Package-by-package mapping

### `sshconf`: ports well, and may come out better ✅

No Java library parses ssh_config and keeps the original bytes. JSch's
`OpenSSHConfig` and Apache MINA's `HostConfigEntry` are lossy and read-only.
That matters less than it sounds. Capsula already **uses its parser only to
read**: it writes by splicing the original lines (`spans`, `splice`,
render-then-reparse). In Java you would write your own lexer (~300–400 LOC),
and three of the documented traps would go away:

- `kv.Value = x` being a silent no-op (unexported `rawValue`)
- hand-built KVs written unindented (unexported `leadingSpace`)
- the `cfg.String()` reformatting

Your own lexer can record the indent, separator (` ` / `=`), and inline comment
for each line as fields, which makes the `checkAlignment` invariant hold by
construction.

**The risk moves rather than disappears.** Your lexer has to match
**OpenSSH's** tokenisation (quoting, `=` with or without spaces, comments,
`Host` with an inline comment, negated patterns), not kevinburke's. Mitigation:
the fixtures in `internal/sshconf/testdata` are language-neutral, so reuse them
as-is. Also keep the Go binary as a **differential oracle**: a tiny Go harness
that loads a file, applies an edit script and prints the bytes, run against the
Java version over the fixtures plus generated variants. `TestRoundTrip` must be
the first Java test to pass.

Java equivalents of the safety properties:

| Go | Java 25 |
|---|---|
| `os.CreateTemp` in same dir | `Files.createTempFile(dir, ".capsula-", ".tmp")` |
| `tmp.Chmod(mode)` | `Files.setPosixFilePermissions` (or create with `PosixFilePermissions.asFileAttribute`) |
| `tmp.Sync()` | `FileChannel.force(true)` |
| `os.Rename` | `Files.move(..., ATOMIC_MOVE, REPLACE_EXISTING)` |
| `MkdirAll(dir, 0700)` | `Files.createDirectories` + explicit perms (umask applies otherwise) |

All of these work in Native Image.

### `effective` (`ssh -G`): trivial ✅

`ProcessBuilder` + `waitFor(timeout)` + `destroyForcibly`. Model `Config` as a
`Map<String, List<String>>` behind a small record. Works in Native Image.

### `keys`: trivial ✅

`Files.readAttributes(p, PosixFileAttributes.class)`. A `Set<PosixFilePermission>`
replaces the `0o077` bit tests. A small helper to convert to and from octal
keeps the tests readable.

### `probe`: simpler in Java ✅

Use a virtual-thread executor, a `Semaphore(12)`, and
`new Socket().connect(addr, 3000)`. Avoid `StructuredTaskScope`, which is still
a preview API in 25 and would need `--enable-preview` in the native build too.
Plain executors are enough. The Go `-race` tests become ordinary concurrency
tests; Java has no equivalent of the race detector.

### `cmd` → picocli: easy, but it's the smallest part ✅

Three flags. picocli with `picocli-codegen` generates the reflection config for
Native Image at compile time, which is a well-trodden path. One compatibility
point: Go's `flag` accepts `-config`, while picocli's convention is `--config`.
Declare both names (`names = {"-config", "--config"}`) so existing scripts and
docs keep working.

picocli's real value here is **subcommands you don't have yet**:
`capsula list`, `capsula check` (probe + audit, exit code for CI), `capsula
show <host>`. Those are cheap once `sshconf`/`probe`/`keys` exist as a library,
and they work without a TTY.

### `ui`: the expensive part ⚠️

Bubble Tea, bubbles/list, huh and lipgloss together provide:

- the Elm-style runtime (`Update` as a pure function, `tea.Cmd`, batch/sequence)
- a list with **fuzzy filtering**, pagination and a help footer
- form inputs with cursor editing, validation and field focus
- `tea.ExecProcess`: release the terminal, hand a real TTY to `ssh`, restore
  on exit
- width measurement that understands graphemes and East Asian wide characters
  (`lipgloss.Width`), and adaptive light/dark colours

**Java options:**

| library | status | Native Image | fit |
|---|---|---|---|
| **TamboUI** | new (Feb 2026, 0.x), Ratatui-inspired | ships reachability metadata; native demos | best fit; has a `tamboui-picocli` module; API still moving |
| JLine 3 | mature terminal layer | works; FFM/exec providers | low-level: you build the runtime and widgets yourself |
| Lanterna 3 | mature, little activity | works with config | its own widget model, dated look; fights the Elm architecture |

The architecture translates well. Sealed interfaces for messages, records for
state, and a pattern-matching `switch` give you a pure
`update(Model, Msg) → (Model, Cmd)` that is as testable as the Go version, and
`pump_test.go` becomes a small test runtime again. Two things still need
building or verifying:

1. **Widgets.** Fuzzy-filtered list and validated multi-field form, unless
   TamboUI's current release covers them. Checked in step 2 (below): the list
   has no filtering and there is no form widget, but both were small to build.
2. **Terminal handoff to ssh** (the `ExecProcess` equivalent): leave raw mode
   and the alt screen, `ProcessBuilder.inheritIO()`, wait, re-enter, and handle
   SIGWINCH during and after. This is the part most likely to leave someone's
   shell broken, and the README already notes it as under-tested in Go.
   Checked in step 3 (below): it works by closing the runner and starting a
   new one, plus a SIGINT handler while ssh runs.

The traps in CLAUDE.md carry over in a new form. `TestFrameNeverExceedsTerminalWidth`
still matters, because Java widgets also overflow. The "call first, then
return" hazard goes away with immutable records.

## Build and release: where it regresses ❌

| | Go today | Java 25 + Native Image |
|---|---|---|
| Cross-compile | 4 targets from one runner | **none**: one native runner per OS/arch (ubuntu x64, ubuntu arm64, macOS arm64, macOS Intel) |
| Build time | seconds | ~1–3 min per target, 2–4 GB RAM |
| Binary size | ~5–6 MB | ~10–25 MB (TamboUI demo ~10 MB) |
| Startup | instant | instant (tens of ms), no difference users would notice |
| Static linking | fully static, no libc constraint on .deb/.rpm | dynamic glibc by default; fully static needs `--static --libc=musl` (verify arm64 support) |
| Packaging | goreleaser: archives, deb, rpm, brew cask | goreleaser `prebuilt` builder is a Pro feature; alternatives are JReleaser (brew, archives) + nfpm standalone (deb/rpm) |
| Toolchain future | Go | **Oracle has detached GraalVM from the Java SE train** and points to Project Leyden for startup and footprint. GraalVM for JDK 25 is LTS (support listed to 2030+), and Mandrel and Liberica NIK continue, but the long-term path past 25 is less certain than Go's |

Note: Leyden (AOT cache) speeds up JVM startup but **does not produce a
standalone binary**. If Native Image's future worries you, the fallback is
"ship a jlink'd runtime", which is a much worse install story for a CLI.

## What you gain

- Java as the implementation language, if that's where you or your
  contributors are more productive. This is the main real reason.
- A parser you own, without the kevinburke workarounds. Much less than it
  was: Go now lexes keyword and Include lines itself (`lex.go`,
  `include.go`) and asks kevinburke only where blocks start and end.
- picocli subcommands for scripting and CI use, though Go could add these
  too, with `cobra` or the standard library.
- Records, sealed types and pattern matching fit the Elm architecture nicely.

## What you lose or put at risk

- Mature, cohesive TUI widgets (Charm) traded for a 0.x library.
- Single-runner cross-compilation and fully static binaries.
- Smaller binaries and fast builds.
- ~2,470 lines of tests that encode hard-won edge cases. These must be ported
  faithfully, not rewritten from memory.
- A toolchain whose vendor has refocused away from it.

## Spike results: step 1 (round trip), 2026-11-29

Code is in [`spike/`](../spike/README.md). **Step 1 passes.**

- A Java 25 `sshconf` (~820 lines with comments, no dependencies) passes every Go `sshconf`
  test, ported one for one against the same fixtures, read in place. That
  includes `TestRoundTrip` on all 8 fixtures. Six new tests cover the
  findings below. 35 tests in total, about 0.15 s.
- A differential test ran Go and Java over the fixtures and 1,800 generated
  ugly configs with random edit scripts. **Every divergence was traced to a
  cause.** None is a Java regression. Where the two disagreed about what a
  line means, `ssh -G` was the referee.
- The design came out simpler. With no separate parse tree, lines are the
  only state, and `checkAlignment` has nothing to check.
- Java-specific traps found and handled:
  - No `0o` octal literal; Java uses `0700`.
  - Reading the file as UTF-8 would break byte-exactness on malformed input.
    Lines are held as ISO-8859-1 byte strings instead.
  - Comparing re-encoded values made untouched malformed lines look changed.
    The comparison now uses decoded values.
- Since then the spike has tracked the Go fixes that change behaviour (new
  keyword position, preamble indent, Include base directory), so the
  differential test keeps comparing like with like.

### Bugs the spike found in the current Go version

These were independent of any rewrite. **All eight are fixed on `master`**
(unreleased; see `CHANGELOG.md`), each pinned by the test named below.

| # | severity | bug | trigger |
|---|---|---|---|
| 1 | **critical** — fixed in #1 (`TestUpdateLastBlockOfFileWithNoTrailingNewline`) | `Update` welds a new keyword onto an unterminated last line: `HostName a.example.com  User me`. ssh then rejects the **entire file**, so every host breaks. If that last line is a comment, the edit silently becomes part of the comment instead. | Edit the last block of a file with no trailing newline and add a keyword, e.g. filling in an empty form field. `TestAddHostAfterFileWithNoTrailingNewline` covers `AddHost` only. |
| 2 | high — fixed in #2 (`TestIncludeVariantsLoad`) | A config containing `Include foo.conf # note` **fails to load at all**. kevinburke splits the arguments on single spaces, and the resulting empty argument resolves to `~/.ssh` itself. | Any Include with a trailing comment, a trailing space, or two spaces between paths |
| 3 | high — fixed in #2 (`TestEditKeepsIncludeInsideABlock`) | Editing a host block that contains an `Include` duplicates the Include line. `Params()` reports it, `MergeParams` passes it through, and `render` writes the node and then appends the "unused" param. | Edit through the form. The copy lands after the block's trailing blank line, and every further edit adds another. |
| 4 | medium — fixed in #3 (`TestEditingAHashValueKeepsIt`) | `#` inside a value is read as a comment: `User deploy#tight` → `deploy` + comment `tight`, but ssh reads `deploy#tight`. Editing such a line writes the wrong value. Command keywords (`ProxyCommand … # x`) are also split, although ssh keeps the `# x`. | `#` without a space before it, or after a command keyword |
| 5 | medium — fixed in #3 (`TestRejectsValuesSshWouldReadDifferently`) | Values that would read back differently, such as `a #b`, are accepted and written. ssh then reads `a`. | Pasted value containing ` #` |
| 6 | low — fixed in #4 (`TestCRLFFilesAreEditable`) | Any CRLF line, or a final whitespace-only line without a newline, makes the file **read-only**: `checkAlignment` fails. This is safe, but the README says CRLF is handled. | Configs edited on Windows |
| 7 | low — fixed in #2 (`TestDecodeNeverResolvesIncludes`) | kevinburke resolves `Include` against the real `~/.ssh` while parsing, even for `-config` files and test fixtures. | Always |
| 8 | test — fixed in #4 | `TestNoBannerWhenPermissionsAreFine` in `internal/ui` fails under umask `002`, because `t.TempDir()` comes out `0775`. | Developer machines with umask 002 |

1, 2, 3, 6 and 7 came from working around `kevinburke/ssh_config`. The fix
was the move the Java spike makes, done **in Go**: about 330 lines (`lex.go`,
`include.go`) that lex keyword and Include lines as OpenSSH does. kevinburke
now only decides where blocks start and end, and is handed text it cannot
miscount (Include lines masked, LF endings). With the spike's differential
test as the oracle, the whole series took three days (PRs #1–#7,
2026-11-29 to 12-01).

After the fixes, Go and Java agree on **every** generated case: 300 ugly
(seed 1), 1,000 clean (seed 11) and 2,000 ugly at a seed neither side had
seen (99).

### Found while fixing

Three more differences from OpenSSH or from hand-written style. The Java spike
had the same behaviour, so the differential test could not see them; both
sides now follow the same rule.

| fixed in | issue |
|---|---|
| #5 | A keyword added to a block landed after its trailing blank line, below any comment introducing the next `Host`. |
| #6 | A keyword added to the preamble was indented like host blocks, even when existing defaults were flush left. |
| #7 | A relative `Include` was resolved next to the including file. OpenSSH resolves it against `~/.ssh`, also for `-F` (checked with `ssh -G` on OpenSSH 10.0), so with `-config` elsewhere Capsula showed and edited hosts ssh never reads. |

### What this changes in the evaluation

- The `sshconf` risk is **retired** for Java. The port is straightforward
  and arguably better.
- The most valuable change the spike pointed to, "own the lexer and fix the
  bugs", is **done, in Go**, in three days. A rewrite no longer buys a better
  parser; Go has the same lexing rules, pinned by tests and by the
  differential test.
- What is left to decide the rewrite is (a) whether Java is the language you
  want to maintain Capsula in, and (b) the risks steps 2–4 test: the UI
  layer, the ssh handoff and the native release pipeline. None of those has
  been tried.
- Recommendation: **unless Java is itself the goal, keep Go.** If it is, the
  cheapest next evidence is step 2 (TamboUI), or the CLI-only alternative
  below, which tests picocli and the Java toolchain without the TUI.
- Not covered yet: Native Image (no GraalVM installed here), and Include
  globbing beyond `*` and `?` (Go's `[^…]` and Java's `[!…]` differ).

## Spike results: step 2 (TUI skeleton), 2026-12-01

Code is in `spike/java/src/main/java/.../ui` (`App`, `Main`; ~390 lines) with
7 tests in `AppTest`. **Step 2 passes**, with the caveats below.

Built on **TamboUI 0.7.0** (released 2026-11-08): `tamboui-tui`,
`tamboui-widgets` and `tamboui-panama-backend`, about 840 KB of jars with no
third-party transitive dependencies.

| exit criterion | result |
|---|---|
| list with filtering | ✅ `/` filters by alias, hostname or user. TamboUI's list has **no filtering**; the app filters its items (case-insensitive subsequence, ~10 lines). Unlike bubbles' fuzzy filter, matches are not ranked. |
| one form with validation | ✅ HostName, User, Port, IdentityFile, ProxyJump; Tab/Shift-Tab/Enter; errors shown per field; focus jumps to the first bad one. There is **no form widget** (TamboUI has `FormState` and `Validators`, but no renderer), so rows of label + `TextInput` are laid out by hand. `TextEditing.handle(state, key, Character::isDigit)` makes a digits-only Port field in one line. Edits go through the spike's `Param.merge` and read-back check, so an edit ssh would read differently is refused and the form stays open. |
| resize at awkward widths | ✅ every mode (list, filter, form with errors, no hosts) at 15 widths × 8 heights, from 0×0 to 200×24, with CJK and emoji aliases: no exceptions, no row wider than the terminal, footer cut with `...` rather than wrapped. |
| frame-width test with no TTY | ✅ `Frame.forTesting(Buffer.empty(rect))` plus `KeyEvent.ofChar/ofKey`. Simpler than Go's `pump_test.go`: `update` is synchronous, so there are no command batches to feed back. |

Findings:

- **Overflow is impossible by construction.** Widgets render into a
  fixed-size cell buffer, so the Bubble Tea trap behind
  `TestFrameNeverExceedsTerminalWidth` cannot happen; the test that remains is
  "renders at every size without throwing". `Overflow.ELLIPSIS` truncates
  single lines.
- **The model is mutable.** TamboUI's widget states (`ListState`,
  `TextInputState`) are mutable objects, so the app is one mutable model
  behind one `update(Event)` method rather than Go's pure
  `Update(model, msg)`. It tests just as easily; it is not the
  records-and-sealed-types design the section above imagined.
- **Real terminal, once, scripted.** Run under a pseudo-terminal
  (`script`), it draws the list, detail pane and footer, quits on `q`, and
  restores the terminal (leaves the alternate screen, shows the cursor).
  Not yet tried by hand, on macOS, or in a native image.
- **Java 25 warns about the Panama backend** ("A restricted method …
  has been called") unless the JVM gets
  `--enable-native-access=ALL-UNNAMED` (for a jar, the manifest's
  `Enable-Native-Access`). The backend ships Native Image reachability
  metadata; untested here, since GraalVM is not installed.
- **A risk for step 3:** `TuiRunner` has no suspend/resume. Handing the
  terminal to ssh means driving the backend directly (leave raw mode and the
  alternate screen, run ssh, re-enter, redraw). That is exactly the part the
  evaluation flagged as most likely to leave a shell broken. (Step 3 found a
  simpler way: close the runner and start a new one.)

## Spike results: step 3 (ssh handoff), 2026-12-01

Code: `Main.loop` and `Main.runAttached`, and `App.requestConnect`; 7 tests in
`HandoffTest`, plus `spike/ptytest`, which drives the real program under a
pseudo-terminal. **Step 3 passes on Linux.** Not tried by hand, on macOS, or
in a native image.

**How.** `TuiRunner` has no suspend/resume, and its input thread reads the
terminal for as long as the runner lives, so ssh cannot share the terminal
with a live runner. Instead, Enter records a connect request and quits the
runner. Closing a runner already restores the terminal completely: the
original termios, the main screen, the cursor, and the previous SIGWINCH
handler. ssh then runs with `ProcessBuilder.inheritIO()`. Afterwards a new
runner starts over the same `App`, so the selection, filter and status
survive, and the new runner reads the terminal size afresh. Nothing drives
the backend by hand, so the step 2 risk was smaller than feared.

Behaviour matches Go: a pattern or unsaved changes refuse to connect, `-F` is
passed only for a non-default config, a non-zero exit is a status rather than
an error, and `--ssh` picks the binary.

| check (pty, OpenSSH 10.0) | result |
|---|---|
| ssh gets a sane terminal | ✅ a stand-in ssh sees `isig icanon echo` and 24×80 |
| keystrokes reach ssh, not TamboUI | ✅ two lines typed into the stand-in arrive intact |
| resize while ssh runs | ✅ the stand-in gets SIGWINCH and 30×100; the next runner draws at 100×30 (80×24 before) |
| exit status shown | ✅ "ssh prod-db exited: status 3"; real ssh to an unresolvable host shows 255 |
| Ctrl-C inside ssh | ✅ the stand-in, and real ssh connecting to a blackhole address: status 130, the UI comes back, and connecting again works |
| terminal after quit | ✅ `stty -g` is identical before and after, in every run |

Findings:

- **The JVM needs a SIGINT handler while ssh runs.** Until ssh puts the
  terminal in raw mode (while connecting, or at a password or host-key
  prompt), Ctrl-C signals the whole foreground process group, the JVM
  included. In a control run without the handler, the JVM exited with
  status 130 and Capsula was gone. A no-op `sun.misc.Signal` handler,
  installed only around the child, fixes it. It must not be `SIG_IGN`,
  which ssh would inherit across exec. It goes through reflection, as
  TamboUI's own `SignalBridge` does, because a direct reference is a
  proprietary-API warning that `-Werror` rejects. Whether Native Image
  supports it is untested.
- **Once ssh is in raw mode, Ctrl-C goes to the remote side**, which is
  ssh's own behaviour. Not tested against a live server, since that needs
  credentials.
- **Not covered:** Ctrl-Z and Ctrl-\ while ssh is connecting. SIGTSTP would
  stop the JVM too, and SIGQUIT makes HotSpot print a thread dump onto the
  terminal; both are expected, not observed. Also not covered: a live
  interactive session, and macOS, where TamboUI's backend reads stdin
  rather than `/dev/tty`.

## If you proceed: a one-week spike with exit criteria

Build the riskiest slices first, on **Linux and macOS, as native binaries**:

1. **Round-trip.** A Java lexer and splice writer that passes `TestRoundTrip`
   on every existing fixture, plus a differential run against the Go binary.
   **Done, 2026-11-29; passes** (results above).
2. **TUI skeleton.** TamboUI list with filtering, one form with validation, a
   resize at awkward widths, and a frame-width test with no TTY.
   **Done, 2026-12-01; passes** (results above), with no fuzzy ranking and
   one scripted terminal run.
3. **ssh handoff.** Press Enter, `ssh` takes over the terminal, exit, the UI
   comes back intact. Also cover Ctrl-C inside ssh and a resize while ssh is
   running.
   **Done, 2026-12-01; passes** on Linux under a pseudo-terminal (results
   above).
4. **Release.** A GitHub Actions matrix producing all 4 native binaries plus
   a .deb, and the size and linkage of each (`ldd`, `otool -L`).

Go ahead only if all four pass. If (2) or (3) needs significant work inside
TamboUI, the estimate below grows.

## Effort estimate (full parity, one developer)

| work | estimate |
|---|---|
| `sshconf` (lexer, splice, edit, save, Include) + tests | 1.5–2 wk |
| `effective`, `keys`, `probe` + tests | 3–4 days |
| picocli entry point + native config | 1 day |
| UI runtime, list, form, confirm, detail, ssh handoff + tests | 2–3 wk |
| CI matrix, native builds, packaging (brew/deb/rpm) | 3–5 days |
| **total** | **~5–7 weeks** |

The spike's ~850-line `sshconf` and 35 tests are a head start on the first
row, and they mirror every Go fix so far. The rest of the estimate is
unchanged. Steps 2 and 3 found no blocker, but they built a skeleton, not
the full interface, and step 4 has not been tried.

## Cheaper alternatives worth considering

- **Keep Go, add the subcommands.** You get the scriptable-CLI benefit
  without the rewrite.
- **Java CLI-only (no TUI).** picocli subcommands over a Java `sshconf`. That
  is roughly 2–3 weeks, has very low Native Image risk, and is a good way to
  test the Java toolchain before committing to the UI port.
