#!/bin/sh
# Spike step 4: facts about a native binary, as one Markdown table row.
# usage: measure.sh BINARY TARGET BUILD_SECONDS
set -e
bin=$1 target=$2 secs=$3
size=$(wc -c < "$bin" | tr -d ' ')
mb=$(awk "BEGIN { printf \"%.1f\", $size / 1048576 }")
case $(uname) in
  Darwin) libs=$(otool -L "$bin" | tail -n +2 | awk '{print $1}' | sed 's|.*/||' | paste -sd, -) ;;
  *)      libs=$(ldd "$bin" | awk '{print $1}' | grep -v vdso | sed 's|.*/||' | paste -sd, -) ;;
esac
[ -n "$libs" ] || libs="none (static)"
# Startup: best of ten runs of --version, in milliseconds.
best=$(python3 -I -c '
import subprocess, sys, time
runs = []
for _ in range(10):
    t = time.perf_counter()
    subprocess.run([sys.argv[1], "--version"], stdout=subprocess.DEVNULL, check=True)
    runs.append(time.perf_counter() - t)
print(f"{min(runs) * 1000:.1f}")
' "$bin")
echo "| $target | $mb MB | ${secs}s | $libs | ${best} ms |"
