# Changelog

All notable changes to Capsula are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `K` and `J` move the selected host up or down past its neighbour, which is
  how to choose which of two overlapping blocks wins. The comment lines
  directly above a `Host` line move with it; blank lines and the file's own
  header stay put, and every moved line keeps its bytes. Moving past a
  `Match` block, across files, or with an `Include` in either block is
  refused.
- `g` edits the defaults at the top of the root config, before the first
  `Host` line: `User`, `Port`, `IdentityFile`, `IdentitiesOnly` and
  `ServerAliveInterval`. Other keywords there are kept. The form warns that
  these win over the same keyword in every host, since ssh uses the first
  value it finds. The first default added to a file that starts with a
  `Host` line is followed by a blank line, so it does not read as part of
  that host.
- Adding a host asks which file it goes into when the config includes other
  files from its top lines. The config itself is the default. Files
  included from inside a `Host` or `Match` block are not offered, since ssh
  reads them only for the hosts that block matches.

### Fixed

- The screen shown when there are no hosts now has a status line. Deleting
  the last host and pressing `q` asked "Discard unsaved changes and quit?"
  where it could not be seen, so `q` seemed to do nothing, and neither did
  the save status.

- Saving no longer touches the configuration from a background goroutine. It
  wrote the file and cleared the unsaved mark there, while the screen was
  reading it, and an edit made while a save was running could be marked
  saved and then lost on quit without a prompt. Saves now write a copy and
  mark only what they wrote.
- The Effective pane is refreshed after a save. It cached each host's
  `ssh -G` answer and kept it after saving, so an edited host showed its old
  settings until Capsula was restarted. While there are unsaved changes it
  now says it shows the saved file.
- Editing the last host of a file that does not end with a newline no longer
  adds one. Changing any value in that host used to change the file's last
  line too.
- Pressing Ctrl-C while ssh is connecting (or at a password prompt) stops
  only ssh. About one time in three under load, it quit Capsula as well:
  Bubble Tea ignores signals while ssh runs, but checks that when it gets to
  the signal, by which time ssh may have exited and Bubble Tea stopped
  ignoring. Capsula now handles SIGINT and SIGTERM itself; SIGINT is ignored,
  since while Capsula has the terminal Ctrl-C is a keypress, not a signal.
- Editing the last host in a file that does not end with a newline no longer
  joins the new keyword onto the file's last line. Before, adding a keyword
  (for example, filling in an empty form field) could write
  `HostName example.com  User me`, a line ssh rejects, which made ssh refuse
  every host in the file. When the last line was a comment, the new keyword
  became part of the comment and the edit was silently lost.
- Editing a host whose block contains an `Include` line no longer writes a
  second copy of that `Include` at the end of the block. Each further edit
  added another copy, and ssh processes every one.
- A config with an `Include` line followed by a comment, a trailing space, or
  two spaces between paths now loads. Before, Capsula refused to open it at
  all.
- Parsing no longer reads files under the real `~/.ssh` behind Capsula's back.
  The parsing library resolved `Include` on its own, even for a `-config` file
  elsewhere; Capsula now does all `Include` resolution itself.

- A `#` inside a value is now read the way ssh reads it: as part of the value
  unless it starts a word. `User deploy#tight` was shown as `deploy` with a
  comment, and editing that line's comment rewrote it as a real comment,
  changing the user. `ProxyCommand`, `LocalCommand`, `RemoteCommand` and
  `KnownHostsCommand` keep everything after the keyword, as ssh does.
- Values that ssh would read back differently are refused instead of written.
  A pasted `a #b` used to be saved as asked and read by ssh as `a`. A comment
  on a command keyword is refused too, since ssh would pass it to the command.
  Spaces around a value are trimmed.
- Files with Windows (CRLF) line endings can be edited. Any CRLF line, or a
  last line of only spaces with no newline, used to make the whole file
  read-only. Edits keep each line's own ending, and new lines use the file's
  dominant one.
- A keyword added to a host now goes after that host's last keyword line.
  It used to land at the very end of the block, below the blank line and any
  comment introducing the next host, where it read as belonging to the wrong
  host. ssh read it correctly either way.
- A keyword added to the defaults at the top of the file is written flush
  left, as top-level defaults usually are, or with the indentation of the
  defaults already there. It used to take the indentation of the host blocks,
  even when the existing defaults were flush left.
- A relative `Include` path is now looked up in `~/.ssh`, as ssh does, rather
  than next to the file that contains it. The two differ for a config given
  with `-config` outside `~/.ssh`: Capsula listed and edited hosts from files
  next to it, while ssh, given the same file with `-F`, read the ones in
  `~/.ssh`.

### Infrastructure

- The test suite passes under any umask. Two interface tests failed under
  umask `002`, because their temporary directory came out group-writable and
  the permission audit rightly flagged it.
- Connecting over ssh is now tested end to end in a real pseudo-terminal, on
  Linux and macOS. The tests check that ssh gets a normal terminal and its
  own keystrokes, and that a resize reaches ssh and then the redrawn list.
  Ctrl-C while ssh is connecting must kill only ssh. The terminal settings
  must be exactly as they were when Capsula quits. Doing this found a data
  race inside Bubble Tea v1.3.10 when the terminal is resized and ssh then
  exits; it looks harmless in practice, and is documented in the test.
- Editing, adding and deleting a host are tested the same way: real
  keypresses into the form, a save, and the file on disk compared byte for
  byte. Quitting with unsaved changes must ask, and declining must keep them.
  Editing the defaults is tested the same way, and `ssh -G` must then use
  them. So is adding a host to an included file.
- Fixed a rare failure in the terminal tests (about one run in 300 under
  load). A step could finish before Capsula had handled its key, because
  a late `ssh -G` answer redrew the text it was waiting for. The next key
  then arrived with it and was read as one key that does nothing. The
  resize check during an ssh handoff also failed once in about 1300 runs,
  with the stand-in ssh never logging the resize while the test waited. It
  now checks the stand-in's log for the new size after ssh exits; the
  cause was not confirmed.

## [0.1.0] - 2026-08-13

First release.

### Added

- Host list with a detail pane, showing each block **as written** alongside the
  **effective** configuration resolved by `ssh -G`, and flagging where the two
  disagree — the case a user cannot see by reading their own file.
- Add, edit and delete hosts. Edits are held in memory until saved, so the file
  on disk is untouched until you ask for it.
- Connect to the selected host with `ssh`, handing over the terminal and taking
  it back afterwards.
- Reachability checks with bounded concurrency, reporting a host behind a
  `ProxyJump` as unanswerable rather than as down.
- Identity file inspection: missing keys, and keys whose permissions ssh will
  reject.
- A permission banner for a config file or `~/.ssh` directory others can write,
  with a confirmed one-key fix that clears only the offending bits.
- Filtering by alias, hostname or user.
- `Include` support: hosts are listed across every included file and edited in
  the file they actually live in.

### Infrastructure

- CI on every push and pull request: `gofmt`, `go vet` and `go test -race` on
  Linux and macOS. Windows is deliberately out of scope — the permission checks
  assert Unix mode bits, which Windows does not model meaningfully.
- Releases build on a `v*` tag: `.tar.gz` archives, `.deb` and `.rpm` packages
  for amd64 and arm64, a Homebrew cask, and `checksums.txt`.

### Notes on behaviour

- **Files are never reformatted.** Writing splices the bytes that were loaded,
  so anything untouched comes back out exactly as it went in — tab indentation,
  `Key=Value` spacing, CRLF endings, a missing trailing newline. Even inside an
  edited block, only lines whose value actually changed are re-rendered.
- **Keywords the form has no field for are preserved.** Editing a host keeps its
  `ControlMaster`, `SetEnv` and everything else, in their original positions.
- **`Match` blocks are shown but never rewritten**, since their conditions
  decide when they fire.
- **Block order is never sorted**, because within ssh's resolution the first
  matching value for a keyword wins.
- **Connecting is refused while there are unsaved changes**, since ssh reads the
  file from disk and would otherwise use settings that differ from the screen.
- A file whose line scan and parse disagree is displayed but not edited.
- Saves are atomic, keep the previous contents at `<file>.capsula.bak`, write
  the config `0600` and create `~/.ssh` as `0700`.
- Values containing newlines are rejected: one would splice arbitrary directives
  into the config, and values are routinely pasted from elsewhere.

[Unreleased]: https://github.com/adriandeleon/Capsula/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/adriandeleon/Capsula/releases/tag/v0.1.0
