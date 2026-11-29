#!/usr/bin/env bash
# Differential test: Go (internal/sshconf via spike/godump) vs the Java spike.
#
# Usage: spike/difftest/run.sh [count] [seed]
#
# Runs every existing fixture with an empty script and with a scripted edit,
# then <count> generated configs with random edit scripts, and prints a tally
# of difference categories. Cases with differences are kept under $OUT.
set -euo pipefail
cd "$(dirname "$0")/../.."
COUNT=${1:-300}
SEED=${2:-1}
OUT=${OUT:-$(mktemp -d)}
HERE=spike/difftest

go build -o "$OUT/godump" ./spike/godump
(cd spike/java && mvn -o -q -DskipTests package)
CP=spike/java/target/classes

run_case() { # dir config script
  "$OUT/godump" "$2" "$3" > "$1/go.json" 2>/dev/null || echo '{"loadError":true}' > "$1/go.json"
  java -cp "$CP" io.github.adriandeleon.capsula.spike.DiffDump "$2" "$3" > "$1/java.json" 2>/dev/null
  python3 "$HERE/compare.py" "$1/go.json" "$1/java.json"
}

declare -A tally
echo "== fixtures"
for f in internal/sshconf/testdata/*.conf; do
  d="$OUT/fixture-$(basename "$f")"; mkdir -p "$d"; : > "$d/script"
  r=$(run_case "$d" "$f" "$d/script"); echo "  $(basename "$f") (no edits): $r"
done
d="$OUT/fixture-messy-edits"; mkdir -p "$d"
cat > "$d/script" <<'EOF'
set db HostName db2.internal
merge bastion.prod User=root Port=
rename quoted quoted2
delete web-*
add newbox HostName=new.example.com User=me
set @global ServerAliveInterval 15
EOF
r=$(run_case "$d" internal/sshconf/testdata/messy.conf "$d/script"); echo "  messy.conf (scripted edits): $r"

echo "== generated ($COUNT, seed $SEED${MODE:+, $MODE})"
python3 "$HERE/gen.py" "$OUT/gen" "$COUNT" "$SEED" ${MODE:-}
for ((n = 0; n < COUNT; n++)); do
  d="$OUT/gen/$n"
  r=$(run_case "$d" "$d/config" "$d/script")
  tally[$r]=$(( ${tally[$r]:-0} + 1 ))
  [[ $r == same ]] && rm -rf "$d"
done
for k in "${!tally[@]}"; do printf '  %-40s %d\n' "$k" "${tally[$k]}"; done | sort
echo "cases with differences kept in $OUT/gen"
