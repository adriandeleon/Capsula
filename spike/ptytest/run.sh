#!/bin/sh
# Spike step 3: runs every ssh-handoff scenario under a pseudo-terminal.
set -e
here=$(cd "$(dirname "$0")" && pwd)
java_dir="$here/../java"
out=$(mktemp -d)
(cd "$java_dir" && mvn -o -q compile dependency:build-classpath -Dmdep.outputFile="$out/cp.txt")
cp="$java_dir/target/classes:$(cat "$out/cp.txt")"
status=0
for s in fake fake-ctrlc real-unreachable real-ctrlc; do
  if timeout 90 python3 -I "$here/drive.py" "$s" "$cp" "$out" > "$out/$s.result" 2>&1; then
    echo "pass  $s"
  else
    echo "FAIL  $s"; sed 's/^/      /' "$out/$s.result"; status=1
  fi
done
echo "logs: $out"
exit $status
