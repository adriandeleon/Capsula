# Java rewrite spike

Throwaway code for [the evaluation](../docs/java-rewrite-evaluation.md).
Step 1: can a Java 25 `sshconf` match the Go one byte for byte? Step 2: a TUI
skeleton on TamboUI. Step 3: hand the terminal to ssh and get it back. Step
4: a picocli entry point, and native binaries on four targets in CI. Not part of the product. Delete this directory when the
decision is made.

```
spike/java       Java 25 port of internal/sshconf + DiffDump, and the
                 TUI in ui/ (Maven, JUnit 6, TamboUI 0.7.0)
spike/godump     Go side of the differential test (imports internal/sshconf)
spike/difftest   generator, comparator, runner, ssh -G referee
spike/ptytest    step 3: drives the TUI and ssh under a pseudo-terminal
spike/native     step 4: measure.sh and the nfpm config for the .deb;
                 the CI side is .github/workflows/spike-native.yml
```

## Run

```sh
cd spike/java && mvn -o test          # 53 tests: 35 sshconf (every Go test, ported, + 6), 7 ui, 7 handoff, 4 cli
spike/difftest/run.sh 300 1           # ugly inputs (CRLF, '#' in values, Include comments)
MODE=clean spike/difftest/run.sh 1000 11   # avoids inputs that used to diverge
spike/difftest/sshcheck.sh <out>/gen/*     # which output does ssh -G accept?
spike/ptytest/run.sh                  # ssh handoff in a real pty (needs python3)
```

`run.sh` prints a tally of difference categories and keeps every differing
case (`config`, `script`, `go.json`, `java.json`) for inspection. Since the Go
fixes (PRs #1–#7), every case agrees in both modes, so any difference now is
a regression on one side. Behaviour changes made in Go should be mirrored
here to keep it that way.

Run the TUI against a config (nothing is written until you press `s`):

```sh
cd spike/java
mvn -o -q dependency:build-classpath -Dmdep.outputFile=/tmp/cp.txt
java --enable-native-access=ALL-UNNAMED -cp "target/classes:$(cat /tmp/cp.txt)" \
  io.github.adriandeleon.capsula.ui.Main [--ssh BIN] [--config FILE] [list]
```

Enter on a host runs `ssh` (or `--ssh BIN`) with the terminal handed over,
and the list comes back when it exits. `list` prints the hosts without
starting the UI.

Build and test the native binary (GraalVM for JDK 25 as `JAVA_HOME`):

```sh
cd spike/java && mvn -Pnative -DskipTests package    # target/capsula
CAPSULA_BIN=$PWD/target/capsula ../ptytest/run.sh
```

## Design differences from the Go version

- **No parse tree.** `ConfFile.lines` is the only state; block spans and
  contents are lexed on demand. Nodes and lines cannot disagree, so
  `checkAlignment` and the "unaligned → read-only" state disappear.
- **Own lexer, following OpenSSH.** `#` starts a comment only at the start of
  a token and outside quotes; ProxyCommand, LocalCommand, RemoteCommand and
  KnownHostsCommand take the raw rest of the line. Both rules were checked
  against `ssh -G` (OpenSSH 10.0). Go now lexes lines the same way
  (`internal/sshconf/lex.go`), but still uses kevinburke for block structure.
- **Bytes, not chars.** Lines are held as ISO-8859-1 strings (one char per
  byte), so malformed UTF-8 round-trips exactly. The public API is Unicode,
  and "unchanged" is decided by comparing decoded forms, never by
  re-encoding.
- **Stricter backstop.** Rendered text is re-lexed, and every keyword line
  must read back as exactly the param that was asked for. Otherwise the edit
  is refused.
