#!/usr/bin/env python3
"""Generate ugly random ssh configs plus edit scripts for the differential test.

Usage: gen.py <out-dir> <count> [seed] [clean]

"clean" avoids the inputs where the two implementations are known to differ
on purpose or because of a Go bug ('#' inside values, comments on Include
lines, CRLF), so any remaining difference is a real divergence in editing.

Writes <out-dir>/<n>/config and <out-dir>/<n>/script for n in 0..count-1.
"""
import os
import random
import sys

KEYS = ["HostName", "hostname", "User", "Port", "IdentityFile", "ProxyJump",
        "ForwardAgent", "LocalForward", "ProxyCommand", "SetEnv", "ServerAliveInterval"]
SEPS = [" ", "  ", "=", " = ", "= ", "\t", " =", "\t= "]
INDENTS = ["", "  ", "    ", "\t", " \t"]
VALUES = ["a.example.com", "10.0.0.1", "deploy", "2222", "~/.ssh/id_ed25519",
          '"/usr/bin/nc %h %p"', '"a b" c', "a#b", "x # y", "josé", "yes",
          "8080 localhost:80", '"quoted # hash"', "TERM=xterm", "a\t b"]
COMMENTS = ["", "", "", " # note", "#tight", " #  spaced ", " # ünïcode"]
PATTERNS = ["web", "db", "web-*", "!web-old", "*.corp", "bastion", "h1", "h2", "nas", "*"]


def header(r):
    pats = r.sample(PATTERNS, r.choice([1, 1, 1, 2, 3]))
    form = r.choice(["Host {p}", "Host {p}", "host {p}", "Host={p}", "  Host {p}",
                     "Host {p}   # trailing", "HOST  {p}", "Match host {p}", "Match all"])
    return form.format(p=" ".join(pats))


def kv(r):
    return r.choice(INDENTS) + r.choice(KEYS) + r.choice(SEPS) + r.choice(VALUES) + r.choice(COMMENTS)


other_choices = ["", "", "   ", "# a comment", "  # indented comment", "#",
                 "Include nonexistent-{}.conf", "  Include missing.conf # c"]
EOLS = ["\n", "\n", "\r\n", "mixed"]
SET_VALUES = VALUES + ["new.example.com", "a #b"]


def other(r):
    return r.choice(other_choices).format(r.randint(0, 9))


def config(r):
    lines = []
    for _ in range(r.randint(0, 3)):
        lines.append(r.choice([kv, other, other])(r))
    for _ in range(r.randint(0, 5)):
        lines.append(header(r))
        for _ in range(r.randint(0, 5)):
            lines.append(r.choice([kv, kv, kv, other])(r))
    eol = r.choice(EOLS)
    out = ""
    for i, l in enumerate(lines):
        e = eol if eol != "mixed" else r.choice(["\n", "\r\n"])
        out += l + e
    if out and r.random() < 0.2:
        out = out.rstrip("\r\n")
    return out


def aliases(text):
    out = []
    for line in text.splitlines():
        f = line.replace("=", " ").split()
        if len(f) >= 2 and f[0].lower() == "host":
            pats = [p for p in f[1:] if not p.startswith("#")]
            pats = pats[:pats.index("#")] if "#" in pats else pats
            pos = [p for p in pats if not p.startswith("!")]
            if pos:
                out.append(pos[0])
    return out or ["web"]


def script(r, text):
    al = aliases(text) + ["@global"]
    ops = []
    for _ in range(r.randint(1, 4)):
        a = r.choice(al)
        op = r.choice(["set", "set", "unset", "merge", "merge", "rename", "add", "delete"])
        if op == "set":
            ops.append("set {} {} {}".format(a, r.choice(KEYS), r.choice(SET_VALUES)))
        elif op == "unset":
            ops.append("unset {} {}".format(a, r.choice(KEYS)))
        elif op == "merge":
            ops.append("merge {} HostName={} User={} Port={}".format(
                a, r.choice(["m.example.com", ""]), r.choice(["mu", ""]), r.choice(["2200", ""])))
        elif op == "rename":
            ops.append("rename {} renamed {}".format(a, r.choice(["", "!old"])))
        elif op == "add":
            ops.append("add new{} HostName=n.example.com User=u".format(r.randint(0, 3)))
        else:
            ops.append("delete {}".format(a))
    return "\n".join(ops) + "\n"


def make_clean():
    global VALUES, COMMENTS, other_choices, EOLS, SET_VALUES
    VALUES = [v for v in VALUES if "#" not in v]
    COMMENTS = [c for c in COMMENTS if c == "" or c.startswith(" #")]
    other_choices = [o for o in other_choices if "#" not in o or o.lstrip().startswith("#")]
    EOLS = ["\n"]
    SET_VALUES = [v for v in SET_VALUES if "#" not in v]


def main():
    out, count = sys.argv[1], int(sys.argv[2])
    r = random.Random(int(sys.argv[3]) if len(sys.argv) > 3 else 1)
    if len(sys.argv) > 4 and sys.argv[4] == "clean":
        make_clean()
    for n in range(count):
        d = os.path.join(out, str(n))
        os.makedirs(d, exist_ok=True)
        text = config(r)
        with open(os.path.join(d, "config"), "w", newline="") as fh:
            fh.write(text)
        with open(os.path.join(d, "script"), "w") as fh:
            fh.write(script(r, text))


main()
