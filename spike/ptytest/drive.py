"""Spike step 3: drives the TUI in a real pty and hands the terminal to ssh.

usage: drive.py SCENARIO COMMAND OUTDIR
  COMMAND is how to start capsula, as a shell string: a native binary, or java -cp ... Main
  fake              stand-in ssh: terminal mode, keystrokes, resize, exit status
  fake-ctrlc        Ctrl-C while the stand-in runs, then connect again
  real-unreachable  real ssh to an unresolvable host (exit 255)
  real-ctrlc        real ssh connecting to a blackhole address, then Ctrl-C
Run through run.sh. Writes SCENARIO.log, .screen and .plain to OUTDIR.
"""
import os, pty, sys, time, select, fcntl, termios, struct, signal, re

HERE = os.path.dirname(os.path.abspath(__file__))
scenario, CMD, SP = sys.argv[1], sys.argv[2], sys.argv[3]
log = os.path.join(SP, f"{scenario}.log")
open(log, "w").close()
ssh = {"real-unreachable": "ssh", "real-ctrlc": "ssh"}.get(scenario, os.path.join(HERE, "fakessh"))
conf = os.path.join(HERE, "real.conf" if scenario.startswith("real") else "fake.conf")

app = f"{CMD} --ssh {ssh} --config {conf}"
# The shell records the terminal settings before and after, to prove they are restored.
shell = f"stty -g > {log}.before; {app}; echo \"exit: $?\" >> {log}; stty -g > {log}.after"

def setsize(fd, rows, cols):
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))

pid, fd = pty.fork()
if pid == 0:
    os.environ["FAKESSH_LOG"] = log
    os.environ["FAKESSH_EXIT"] = "3"
    os.execvp("bash", ["bash", "--norc", "-c", shell])
setsize(fd, 24, 80)
out = bytearray()

def pump(secs):
    end = time.time() + secs
    while time.time() < end:
        r, _, _ = select.select([fd], [], [], 0.05)
        if r:
            try: out.extend(os.read(fd, 65536))
            except OSError: return False
    return True

def plain():
    # the renderer moves the cursor over blank cells, so compare without escapes or spaces
    return re.sub(rb"\x1b\[[0-9;?]*[A-Za-z]|\x1b[()][0-9A-Za-z]|\s", b"", bytes(out))

def wait_for(pat, secs=15):
    pat = re.sub(rb" ", b"", pat)
    end = time.time() + secs
    while time.time() < end:
        if re.search(pat, plain(), re.S): return True
        if not pump(0.1): break
    return False

def save():
    # On failure too, so a broken run can be inspected.
    open(os.path.join(SP, f"{scenario}.screen"), "wb").write(bytes(out))
    open(os.path.join(SP, f"{scenario}.plain"), "wb").write(plain())

import atexit
atexit.register(save)

def send(b, pause=0.4):
    os.write(fd, b); pump(pause)

ok = wait_for(rb"Hosts \d")
if scenario == "fake":
    send(b"j"); send(b"\r")
    assert wait_for(rb"FAKESSH READY"), "fake ssh never started"
    send(b"hello there\r")
    setsize(fd, 30, 100); os.kill(pid, 0); pump(0.2)
    # SIGWINCH goes to the foreground process group of the pty
    pgid = os.tcgetpgrp(fd); os.killpg(pgid, signal.SIGWINCH); pump(0.5)
    send(b"second\r", 1.5)
    assert wait_for(rb"exited: status 3"), "UI did not come back with the status"
    # the next runner must draw at the new size
    pos = [(int(r), int(c)) for r, c in re.findall(rb"\x1b\[(\d+);(\d+)H", bytes(out[out.rfind(b"FAKESSH READY"):]))]
    assert max(p[1] for p in pos) == 100 and max(p[0] for p in pos) == 30, "not redrawn at 100x30"
    send(b"q", 1.5)
elif scenario == "fake-ctrlc":
    send(b"j"); send(b"\r")
    assert wait_for(rb"FAKESSH READY")
    send(b"\x03", 1.5)   # cooked mode: SIGINT to the whole group, JVM included
    assert wait_for(rb"exited: status 130"), "UI did not come back after Ctrl-C"
    send(b"j"); send(b"\r")  # and connecting still works afterwards
    assert wait_for(rb"FAKESSH READY.*FAKESSH READY", 5) or plain().count(b"FAKESSHREADY") >= 2
    send(b"x\r"); send(b"y\r", 1.5)
    assert wait_for(rb"exited: status 3")
    send(b"q", 1.5)
elif scenario == "real-unreachable":
    send(b"\r", 3)
    assert wait_for(rb"exited: status 255", 15)
    send(b"q", 1.5)
elif scenario == "real-ctrlc":
    send(b"j"); send(b"\r", 2.0)     # connecting to a blackhole address; ssh is waiting
    send(b"\x03", 2.0)
    assert wait_for(rb"ssh blackhole exited: status 130", 10), "UI did not come back"
    send(b"q", 1.5)
pump(2)
open(os.path.join(SP, f"{scenario}.plain"), "wb").write(plain())
try: os.waitpid(pid, 0)
except ChildProcessError: pass
open(os.path.join(SP, f"{scenario}.screen"), "wb").write(bytes(out))
print(scenario, "OK" if ok else "UI never drew")
print(open(log).read())
b, a = open(log + ".before").read(), open(log + ".after").read()
print("stty restored:", b == a)
sys.exit(0 if ok and b == a else 1)
