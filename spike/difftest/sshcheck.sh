#!/usr/bin/env bash
# For every kept case whose bytes differ, ask ssh which output it accepts.
# Usage: spike/difftest/sshcheck.sh <case-dir>...
# Prints one tally line per (go, java) verdict pair: "ok" = ssh -G parses the
# written file, "bad" = ssh rejects it.
for d in "$@"; do
  [[ -f $d/go.json && -f $d/java.json ]] || continue
  cmp -s <(jq -c '[.files[]?.bytes]' "$d/go.json") <(jq -c '[.files[]?.bytes]' "$d/java.json") && continue
  v=""
  for side in go java; do
    jq -j '.files[0].bytes // ""' "$d/$side.json" > "$d/$side.out.conf"
    if ssh -G -F "$d/$side.out.conf" probe-host >/dev/null 2>&1; then v+="$side=ok "; else v+="$side=bad "; fi
  done
  echo "$v"
done | sort | uniq -c
