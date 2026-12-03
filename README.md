# Capsula

A terminal UI for managing `~/.ssh/config`, built on the principle that it is
*your* file: Capsula edits what you ask it to and gives everything else back
byte for byte.

Status: **usable**, not yet tagged. Browse, add, edit, delete, save, connect and
reachability checks all work. Key generation and `ssh-copy-id` are not wired up
yet — see [Not done yet](#not-done-yet).

## Install

Capsula needs an `ssh` binary on `PATH` (OpenSSH 6.8 or newer, for `ssh -G`).

**macOS** — Intel and Apple Silicon:

```sh
brew install adriandeleon/tap/capsula
```

**Debian / Ubuntu** — download the `.deb` for your architecture from the
[latest release](https://github.com/adriandeleon/Capsula/releases/latest):

```sh
sudo dpkg -i capsula_<version>_linux_amd64.deb   # or _arm64
```

**Fedora / RHEL**:

```sh
sudo rpm -i capsula_<version>_linux_amd64.rpm    # or _arm64
```

**From source** — requires Go 1.26 or newer (declared in `go.mod`):

```sh
go install github.com/adriandeleon/Capsula/cmd/capsula@latest
```

Or from a checkout, `make build` for `./capsula`, or `make install` into
`$GOBIN`.

Binaries are unsigned and un-notarized. The Homebrew cask strips the macOS
quarantine attribute on install so Gatekeeper does not block them.

## Usage

```sh
capsula                       # ~/.ssh/config
capsula -config ./some.conf   # a specific file
capsula -ssh /usr/bin/ssh     # a specific ssh binary
capsula -version
```

As with `ssh -F`, a relative `Include` path in any config is looked up in
`~/.ssh`, not next to the file that contains it.

When the config includes other files from its top lines, before its first
`Host`, adding a host asks which file it goes into; the config itself is
the default. ssh reads an included file's hosts where its `Include` line is,
so they come before the config's own. A file included from inside a `Host`
or `Match` block is not offered: ssh reads it only for the hosts that block
matches, so a host added there would be listed but ignored for every
other. Existing hosts are always edited in the file they are in.

| key     | action                                             |
| ------- | -------------------------------------------------- |
| `a`     | add a host                                         |
| `e`     | edit the selected host                             |
| `d`     | delete it (asks first)                             |
| `K` `J` | move it up or down past its neighbour              |
| `g`     | edit the defaults at the top of the config         |
| `s`     | save to disk                                       |
| `enter` | connect with `ssh`                                 |
| `r`     | check reachability                                 |
| `p`     | fix config permissions (asks first)                |
| `/`     | filter, by alias, hostname or user                 |
| `q`     | quit (asks first if there are unsaved changes)     |

Edits are held in memory until you press `s`, so the file on disk is untouched
until you say so. Connecting is refused while there are unsaved changes, since
ssh reads the file from disk and would otherwise use settings that differ from
what is on screen. For the same reason, the Effective pane says "saved file"
while there are unsaved changes: it is what ssh says about the file on disk.

Moving a host is how you choose which of two overlapping blocks wins, since
ssh takes the first value it finds for each keyword. The comment lines
directly above a `Host` line move with it, as its label; blank lines stay
where they are. A host is never moved past a `Match` block, into another
file, or when it contains an `Include`, because each of those changes what
ssh reads in ways the list does not show.

`g` edits the keywords at the top of the config, before its first `Host`
line: `User`, `Port`, `IdentityFile`, `IdentitiesOnly` and
`ServerAliveInterval`, keeping any others written there. Despite the usual
name, these are not fallbacks. ssh takes the first value it finds, so a
`User` set there wins over the `User` in every host below it, and the form
says so. For a fallback, use a `Host *` block at the end of the file. Only the
root config's defaults are offered: an included file's top lines apply
wherever its `Include` sits, which may be inside a `Host` block.

## Design notes

Three decisions shape everything else.

### Writing splices the original bytes

`~/.ssh/config` is hand-edited, so a tool that reformats it is a tool people
uninstall. Capsula keeps the bytes it loaded, and writing means emitting the
original lines for every block the user did not touch. Round-tripping an
unedited file is exact *by construction* rather than by any library's diligence
— which also makes CRLF files, missing trailing newlines and unusual spacing
correct for free.

This matters concretely. Capsula parses with
[`kevinburke/ssh_config`](https://github.com/kevinburke/ssh_config), whose
parser is excellent, but whose `Config.String()` is lossy in two ways that show
up immediately on a real config:

| written        | `Config.String()` returns |
| -------------- | ------------------------- |
| `\tUser ops`   | `&nbsp;User ops` (tab collapsed to one space) |
| `HostName=box` | `HostName = box`          |

Both come from unexported fields — `leadingSpace` is a column count re-emitted
as spaces, and `hasEquals` is a bool. There is a third, sharper edge: `KV.String()`
prefers an unexported `rawValue` over the public `Value` field, and `rawValue` is
set for *every* parsed line, so mutating the parse tree directly compiles, runs,
reports success, and writes the old value.

Even within an edited block, only lines whose value actually changed are
re-rendered; the rest are emitted verbatim, so one edit does not restyle its
neighbours.

`TestRoundTrip` pins all of this against fixtures containing tab indentation,
`Key=Value` forms, inline comments, negated patterns, quoted values, CRLF
endings and a file with no trailing newline.

### Truth comes from `ssh -G`, not from our parser

Precedence in `ssh_config` is subtle: first value wins per keyword, `Match`
blocks are evaluated in order and can run commands, `Include` splices files
inline, and tokens like `%h` are expanded late. Reimplementing that reliably
produces confident wrong answers — showing `Port 22` because that is what the
block on screen says, when a `Host *` further up already set `2222`.

So there are two representations. The parse tree is for **editing**; `ssh -G` is
for **truth**. The detail pane shows both and flags where they disagree:

```
Effective  (ssh -G)
  hostname bastion.example.com
  user ops
  port 2222      ← block says 22
  key missing: ~/.ssh/id_ed25519_prod
```

### An edit never drops what the form cannot show

There are well over a hundred ssh keywords and the form has six fields. A form
that rebuilt a block from its own inputs would delete every keyword it has no
field for — someone's `ControlMaster`, `SetEnv`, `LocalForward` — which is data
loss wearing the costume of an edit. So the block's existing parameters are the
base and only managed keywords are touched, keeping their original position
(within a block, ssh uses the first value it finds for a keyword). Repeated
keywords such as `IdentityFile` keep their later occurrences, since a
single-valued field has nothing sensible to say about the second one.

### Permission problems are shown, not fixed behind your back

ssh refuses a config file other users can write ("Bad owner or permissions"),
and every host stops working at once with a message that does not obviously
point at a permission bit. A `~/.ssh` others can write is not checked by ssh at
all, but it lets a local user swap your config or keys out — so locking down the
keys inside does not save you.

Both are reported in a banner that stays put, with `p` to fix. Capsula does not
chmod on its own initiative: permissions on a directory you created are yours to
choose. The fix clears only the offending bits, and the banner clears only
because a re-audit found nothing, never because the chmod was assumed to have
worked.

Group- or world-*readable* is deliberately not reported. ssh does not care, it
leaks nothing but filenames, and warning about it would train you to ignore the
line that carries the two problems that matter.

### Probes report Unknown rather than guess

A red dot next to a host the user knows is up costs more trust than showing
nothing. A host behind `ProxyJump` cannot be dialled directly from here even
though ssh connects to it fine, so it is reported as skipped, never as down.

## Safety

- Writes are atomic: temp file in the same directory, `fsync`, rename. A crash
  mid-save leaves the old file or the new one, never half of either.
- The previous contents are kept at `<file>.capsula.bak`.
- The config is written `0600` and `~/.ssh` is created `0700`, since ssh refuses
  group- or world-accessible files.
- Values containing newlines are rejected. A value is often pasted from
  elsewhere, and a newline would splice arbitrary directives into the config.
- `Match` blocks are shown but never rewritten — their conditions decide when
  they fire.
- If the line scan and the parser disagree about a file's structure, that file
  becomes read-only rather than being spliced against the wrong lines.

## Development

```sh
make test    # go test ./...
make race    # the race detector; probe fans out a goroutine per host
make lint    # gofmt -l . && go vet ./...
```

There is no TTY in the test suite. `Update` is a pure function of
`(model, message)`, so the whole interface — including layout at awkward
terminal sizes — is driven in-process. `internal/ui/pump_test.go` is a
miniature Bubble Tea runtime for the parts that are message-driven rather than
synchronous; without it a form silently sits on its first field, which looks
exactly like an application bug.

Connecting is the exception, because it hands the terminal to `ssh`, which no
in-process test can see. `cmd/capsula/handoff_test.go` runs Capsula in a real
pseudo-terminal, with a stand-in for ssh. It checks the terminal mode ssh
gets, that keystrokes reach it, a resize during ssh, Ctrl-C while ssh is
connecting, and that the terminal is restored. `cmd/capsula/editing_test.go`
does the same for editing: it edits, adds and deletes hosts with real
keypresses, saves, and compares the file on disk byte for byte, with real
`ssh -G` judging the added host. Both take well under a second (`-short`
skips them).

## Layout

```
cmd/capsula        entry point
internal/sshconf   parse, edit, write; byte-exact round-trip
internal/effective ssh -G wrapper
internal/keys      IdentityFile resolution and permission checks
internal/probe     bounded-concurrency reachability
internal/ui        Bubble Tea models
```

All I/O happens inside a `tea.Cmd`; `Update` is a pure function of
`(model, message)`. That is what lets the whole interface — including layout at
awkward terminal sizes — be tested in-process without a TTY and without spawning
`ssh`.

## Not done yet

- `ssh-copy-id` and key generation (`internal/keys` inspects and repairs
  permissions, but does not create keys).
- Creating a new file to add a host to, such as a new file in a `conf.d/`
  that the config includes with a wildcard. Only files that already exist
  are offered.
- Editing `Match` blocks, and the top-of-file defaults of an included file.

The interactive path is only partly verified. Connecting and editing are
tested with real keypresses in a pseudo-terminal (above), but nothing tests a
live ssh session against a real server.

## License

MIT — see [LICENSE](LICENSE). Third-party attributions are in
[NOTICE](NOTICE); changes are recorded in [CHANGELOG.md](CHANGELOG.md).
