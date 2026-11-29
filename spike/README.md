# Java rewrite spike

Throwaway code for step 1 of [the evaluation](../docs/java-rewrite-evaluation.md):
can a Java 25 `sshconf` match the Go one byte for byte? Not part of the
product. Delete this directory when the decision is made.

```
spike/java       Java 25 port of internal/sshconf + DiffDump (Maven, JUnit 6)
spike/godump     Go side of the differential test (imports internal/sshconf)
spike/difftest   generator, comparator, runner, ssh -G referee
```

## Run

```sh
cd spike/java && mvn -o test          # 35 tests: every Go sshconf test, ported, + 6 new
spike/difftest/run.sh 300 1           # ugly inputs (CRLF, '#' in values, Include comments)
MODE=clean spike/difftest/run.sh 1000 11   # excludes the known divergences
spike/difftest/sshcheck.sh <out>/gen/*     # which output does ssh -G accept?
```

`run.sh` prints a tally of difference categories and keeps every differing
case (`config`, `script`, `go.json`, `java.json`) for inspection.

## Design differences from the Go version

- **No parse tree.** `ConfFile.lines` is the only state; block spans and
  contents are lexed on demand. Nodes and lines cannot disagree, so
  `checkAlignment` and the "unaligned → read-only" state disappear.
- **Own lexer, following OpenSSH.** `#` starts a comment only at the start of
  a token and outside quotes; ProxyCommand, LocalCommand, RemoteCommand and
  KnownHostsCommand take the raw rest of the line. Both rules were checked
  against `ssh -G` (OpenSSH 10.0).
- **Bytes, not chars.** Lines are held as ISO-8859-1 strings (one char per
  byte), so malformed UTF-8 round-trips exactly. The public API is Unicode,
  and "unchanged" is decided by comparing decoded forms, never by
  re-encoding.
- **Stricter backstop.** Rendered text is re-lexed, and every keyword line
  must read back as exactly the param that was asked for. Otherwise the edit
  is refused.
