#!/usr/bin/env python3
"""Compare godump and DiffDump output for one case and classify the differences.

Usage: compare.py <go.json> <java.json>
Prints one line: "same", or a comma-separated list of difference categories.
"""
import json
import sys


def norm_blocks(blocks):
    out = []
    for b in blocks or []:
        b = dict(b)
        # Library quirks, not behaviour: kevinburke reports the preamble as
        # pattern "*" and parses Match conditions as if they were Host patterns.
        if b["kind"] in ("global", "match"):
            b["patterns"] = None
        out.append(b)
    return out


def main():
    g = json.load(open(sys.argv[1]))
    j = json.load(open(sys.argv[2]))
    if g.get("loadError"):
        print("go-load-error")
        return
    cats = []
    if norm_blocks(g["before"]) != norm_blocks(j["before"]):
        cats.append("parse")
    if g["ops"] != j["ops"]:
        cats.append("ops")
    gb = [f["bytes"] for f in g["files"] or []]
    jb = [f["bytes"] for f in j["files"] or []]
    if gb != jb:
        gi = sum(b.lower().count("include") for b in gb)
        ji = sum(b.lower().count("include") for b in jb)
        cats.append("bytes:go-include-dup" if gi > ji else "bytes")
    if [f["editable"] for f in g["files"] or []] != [f["editable"] for f in j["files"] or []]:
        cats.append("editable")
    print(",".join(cats) if cats else "same")


main()
