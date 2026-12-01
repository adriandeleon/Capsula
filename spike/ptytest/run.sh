#!/bin/sh
# Spike step 3: runs the ssh-handoff scenarios under a pseudo-terminal.
#
#   run.sh                       the JVM build (compiles spike/java first)
#   CAPSULA_BIN=path run.sh      a native binary instead
#   SCENARIOS="fake" run.sh      a subset (default: all four)
set -e
here=$(cd "$(dirname "$0")" && pwd)
out=$(mktemp -d)
if [ -n "$CAPSULA_BIN" ]; then
  cmd=$CAPSULA_BIN
else
  java_dir="$here/../java"
  (cd "$java_dir" && mvn -o -q compile dependency:build-classpath -Dmdep.outputFile="$out/cp.txt")
  cmd="java --enable-native-access=ALL-UNNAMED -cp $java_dir/target/classes:$(cat "$out/cp.txt") io.github.adriandeleon.capsula.ui.Main"
fi
# timeout is GNU coreutils; macOS has it only as gtimeout, if at all.
limit=""
if command -v timeout >/dev/null 2>&1; then limit="timeout 90"; elif command -v gtimeout >/dev/null 2>&1; then limit="gtimeout 90"; fi
status=0
for s in ${SCENARIOS:-fake fake-ctrlc real-unreachable real-ctrlc}; do
  if $limit python3 -I "$here/drive.py" "$s" "$cmd" "$out" > "$out/$s.result" 2>&1; then
    echo "pass  $s"
  else
    echo "FAIL  $s"; sed 's/^/      /' "$out/$s.result"; status=1
  fi
done
echo "logs: $out"
exit $status
