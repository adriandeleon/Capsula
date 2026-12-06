//go:build linux || darwin

package main

// The ssh handoff, end to end: capsula runs in a real pseudo-terminal, Enter
// hands the terminal to ssh (tea.ExecProcess), and the UI must come back
// intact. Model tests cannot see any of this: whether ssh gets a cooked
// terminal and its own keystrokes, whether a resize during ssh reaches it and
// the UI afterwards, whether Ctrl-C while ssh connects kills Capsula too, and
// whether the terminal is left exactly as it was found.
//
// The test binary doubles as capsula (TestMain), so nothing is built first.
// A shell script stands in for ssh and reports what it was handed.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	if os.Getenv("CAPSULA_TEST_RUN_MAIN") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeSSH answers "ssh -G" like ssh, and otherwise behaves like an
// interactive session: it logs its arguments, terminal size and mode, logs
// SIGWINCH, reads two lines and exits 3.
const fakeSSH = `#!/bin/sh
if [ "$1" = "-G" ]; then
  printf 'hostname prod.invalid\nport 22\nuser ops\n'
  exit 0
fi
log=${FAKESSH_LOG:?}
echo "args: $*" >> "$log"
echo "size: $(stty size)" >> "$log"
echo "mode: $(stty -a | tr ' ' '\n' | grep -E '^-?(icanon|isig|echo)$' | sort | tr '\n' ' ')" >> "$log"
trap 'echo "winch: $(stty size)" >> "$log"' WINCH
# A trapped signal (the resize's SIGWINCH) interrupts read, and dash
# reports that like end of input. The test sends only non-empty lines, so
# read until one arrives; the cap ends the loop at a real end of input.
readline() {
  tries=0
  while [ "$tries" -lt 50 ]; do
    read -r line
    [ -n "$line" ] && return
    tries=$((tries + 1))
  done
  exit 1
}
echo FAKESSH READY
readline
echo "read: $line" >> "$log"
readline
echo "read: $line" >> "$log"
exit 3
`

const handoffConfig = `Host prod-db
  HostName prod.invalid
  User ops
`

// session is capsula running in a pseudo-terminal.
type session struct {
	t      *testing.T
	master int
	path   string       // the slave's
	before unix.Termios // as the test set it up, before capsula started
	cmd    *exec.Cmd
	log    string
	dir    string

	mu       sync.Mutex
	out      bytes.Buffer
	done     chan error
	readDone chan struct{}
}

func startSession(t *testing.T, sshBin, config string) *session {
	t.Helper()
	return startSessionWith(t, sshBin, map[string]string{"config": config})
}

// startSessionWith writes files (by name, relative to the session's
// directory, which is also $HOME) and runs capsula on the one named config.
func startSessionWith(t *testing.T, sshBin string, files map[string]string) *session {
	t.Helper()
	dir := t.TempDir()
	// Capsula warns, in a banner, about a group-writable directory.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	conf := filepath.Join(dir, "config")
	master, slave, path, err := openPTY()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	s := &session{t: t, master: master, path: path, log: filepath.Join(dir, "fakessh.log"),
		done: make(chan error, 1), readDone: make(chan struct{})}
	s.resize(24, 80)
	s.before = s.termios()

	// tty owns the slave descriptor from here on: closing the number by hand
	// as well would let its finalizer close it again later, by which time a
	// parallel test may have that number for its own pty, and hang up its
	// capsula.
	tty := os.NewFile(uintptr(slave), "pty-slave")
	s.cmd = exec.Command(os.Args[0], "-config", conf, "-ssh", sshBin)
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = tty, tty, tty
	// HOME is empty so nothing reads the real ~/.ssh.
	// Under -race the child is instrumented too; its reports go to a file,
	// since its stderr is the pty.
	s.cmd.Env = append(os.Environ(), "CAPSULA_TEST_RUN_MAIN=1", "TERM=xterm-256color", "HOME="+dir, "FAKESSH_LOG="+s.log,
		"GORACE=log_path="+filepath.Join(dir, "race"))
	s.dir = dir
	// A session of its own with the pty as controlling terminal, as a shell
	// would start it, so Ctrl-C and SIGWINCH reach its foreground group.
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go s.read()
	go func() { s.done <- s.cmd.Wait() }()
	t.Cleanup(func() {
		// The whole group: a stand-in ssh still running holds the slave open.
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		<-s.done
		s.done <- nil
		tty.Close()
		// The master is closed only once the reader has stopped, for the same
		// reason: a read on a closed number can be another test's pty.
		select {
		case <-s.readDone:
			unix.Close(master)
		case <-time.After(5 * time.Second):
			t.Log("pty reader did not stop; leaving the master open")
		}
	})
	return s
}

// read collects output, answering the terminal queries a real terminal
// emulator would, so nothing waits for a reply that never comes.
func (s *session) read() {
	defer close(s.readDone)
	buf := make([]byte, 4096)
	for {
		n, err := unix.Read(s.master, buf)
		if n == 0 && err == nil {
			return // macOS: no slave left open
		}
		if n > 0 {
			chunk := buf[:n]
			s.mu.Lock()
			s.out.Write(chunk)
			s.mu.Unlock()
			if q := terminalQueries.FindAll(chunk, -1); len(q) > 0 {
				s.t.Logf("%s queries %q", time.Now().Format("15:04:05.000"), q)
			}
			if bytes.Contains(chunk, []byte("\x1b]11;?")) {
				s.send("\x1b]11;rgb:0000/0000/0000\x1b\\")
			}
			if bytes.Contains(chunk, []byte("\x1b[6n")) {
				s.send("\x1b[1;1R")
			}
		}
		if err != nil && !errors.Is(err, unix.EINTR) {
			return
		}
	}
}

func (s *session) send(keys string) {
	s.t.Logf("%s send %q", time.Now().Format("15:04:05.000"), keys)
	if _, err := unix.Write(s.master, []byte(keys)); err != nil {
		s.t.Errorf("write to pty: %v", err)
	}
}

func (s *session) resize(rows, cols uint16) {
	if err := unix.IoctlSetWinsize(s.master, unix.TIOCSWINSZ, &unix.Winsize{Row: rows, Col: cols}); err != nil {
		s.t.Fatal(err)
	}
}

// terminalQueries are requests a terminal emulator would answer; logged with
// -v, since an unanswered one can stall a program.
var terminalQueries = regexp.MustCompile("\x1b\\][0-9]+;\\?|\x1b\\[[0-9]*n|\x1b\\[>?c|\x1b\\[\\?[0-9;]*\\$p|\x1b\\[\\?u")

var escapes = regexp.MustCompile(`\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[=>78]`)

// screen is everything printed so far, without escape sequences.
func (s *session) screen() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return escapes.ReplaceAllString(s.out.String(), "")
}

// compact drops whitespace, because renderers move the cursor over blanks.
func compact(str string) string {
	return strings.Join(strings.Fields(str), "")
}

// waitFor waits until the screen contains want n times (whitespace ignored).
func (s *session) waitFor(want string, n int) {
	s.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Count(compact(s.screen()), compact(want)) >= n {
			return
		}
		select {
		case err := <-s.done:
			s.done <- err
			s.t.Fatalf("capsula exited (%v) while waiting for %q; screen:\n%s", err, want, tail(s.screen()))
		case <-time.After(20 * time.Millisecond):
		}
	}
	s.t.Fatalf("timed out waiting for %q; screen:\n%s", want, tail(s.screen()))
}

// waitLog waits until the stand-in's log contains want.
func (s *session) waitLog(want string) string {
	s.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(s.log)
		if strings.Contains(string(b), want) {
			return string(b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	b, _ := os.ReadFile(s.log)
	s.t.Fatalf("fake ssh log never showed %q:\n%s", want, b)
	return ""
}

// quit presses q and expects a clean exit.
func (s *session) quit() {
	s.t.Helper()
	s.send("q")
	select {
	case err := <-s.done:
		s.done <- err
		if err != nil {
			s.t.Fatalf("capsula exited with %v%s; screen:\n%s", err, s.raceReports(), tail(s.screen()))
		}
	case <-time.After(15 * time.Second):
		b, _ := os.ReadFile(s.log)
		s.t.Fatalf("capsula did not quit; fake ssh log:\n%s\nscreen:\n%s", b, tail(s.screen()))
	}
}

// raceReports returns any race detector reports the child wrote.
func (s *session) raceReports() string {
	files, _ := filepath.Glob(filepath.Join(s.dir, "race.*"))
	var b strings.Builder
	for _, f := range files {
		data, _ := os.ReadFile(f)
		b.WriteString("\n" + string(data))
	}
	return b.String()
}

// termios reads the terminal's settings through a fresh descriptor: macOS
// revokes every open descriptor on a terminal when its session leader,
// capsula, exits, so the descriptor capsula was started with is no use afterwards.
func (s *session) termios() unix.Termios {
	s.t.Helper()
	fd, err := unix.Open(s.path, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		s.t.Fatal(err)
	}
	defer unix.Close(fd)
	tio, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		s.t.Fatal(err)
	}
	return *tio
}

func tail(s string) string {
	if len(s) > 3000 {
		return "…" + s[len(s)-3000:]
	}
	return s
}

func writeFakeSSH(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fakessh")
	if err := os.WriteFile(p, []byte(fakeSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func skipShort(t *testing.T) {
	if testing.Short() {
		t.Skip("drives a real pseudo-terminal; skipped with -short")
	}
}

func TestHandoffGivesSshTheTerminalAndTakesItBack(t *testing.T) {
	skipShort(t)
	t.Parallel()
	s := startSession(t, writeFakeSSH(t), handoffConfig)
	s.waitFor("prod-db", 1)

	s.send("\r")
	s.waitFor("FAKESSH READY", 1)
	log := s.waitLog("mode:")
	if !strings.Contains(log, "-F ") || !strings.Contains(log, " prod-db") {
		t.Errorf("ssh arguments: want -F <config> prod-db, got\n%s", log)
	}
	if !strings.Contains(log, "size: 24 80") {
		t.Errorf("ssh should see the terminal's size:\n%s", log)
	}
	if !strings.Contains(log, "mode: echo icanon isig") {
		t.Errorf("ssh should get a cooked terminal (echo, icanon, isig):\n%s", log)
	}

	s.send("hello there\r")
	s.waitLog("read: hello there") // keystrokes reach ssh, not Bubble Tea
	resized := !raceEnabled
	if resized {
		// The resize is checked once ssh has exited, not awaited here. The
		// stand-in's trap runs when the shell gets to it, and once in about
		// 1300 runs under load it never did while the test waited, perhaps
		// because the signal landed just as dash was entering read. Sending
		// the next line first lets that read return; the log must still
		// show the new size before ssh exits.
		s.resize(30, 100)
	} else {
		// Bubble Tea v1.3.10 reads Program.ttyOutput from its SIGWINCH
		// goroutine (checkResize) while RestoreTerminal rewrites it
		// (initInput), unsynchronised, so any resize plus a handoff is a
		// report under -race. It writes back the same *os.File, so it is
		// harmless in practice; the resize is checked without -race (make
		// test, and a separate CI step).
		t.Log("-race: skipping the resize during ssh (Bubble Tea checkResize/initInput race)")
	}
	s.send("second\r")
	s.waitFor("ssh prod-db exited: exit status 3", 1)
	if resized {
		s.waitLog("winch: 30 100")
	}

	// The UI must be redrawn for the size it was resized to while ssh ran.
	s.mu.Lock()
	start := bytes.LastIndex(s.out.Bytes(), []byte("FAKESSH READY"))
	after := escapes.ReplaceAllString(string(s.out.Bytes()[start:]), "")
	s.mu.Unlock()
	widest := 0
	for _, line := range strings.FieldsFunc(after, func(r rune) bool { return r == '\n' || r == '\r' }) {
		widest = max(widest, len([]rune(line)))
	}
	t.Logf("widest line after the handoff: %d columns", widest)
	if resized && (widest <= 80 || widest > 100) {
		t.Errorf("after the handoff the widest line is %d columns; want the new width, 81 to 100", widest)
	}

	s.quit()
	if after := s.termios(); after != s.before {
		t.Errorf("terminal settings changed:\nbefore %+v\nafter  %+v", s.before, after)
	}
}

// Ctrl-C before ssh has put the terminal in raw mode (connecting, a password
// prompt) signals the whole foreground process group, capsula included, and
// only ssh should die. Bubble Tea's own handler loses this race when its
// goroutine runs after ssh has exited (see handleSignals); under load it did
// about one run in three.
func TestCtrlCDuringSshKillsOnlySsh(t *testing.T) {
	skipShort(t)
	t.Parallel()
	s := startSession(t, writeFakeSSH(t), handoffConfig)
	s.waitFor("prod-db", 1)

	s.send("\r")
	s.waitFor("FAKESSH READY", 1)
	s.waitLog("mode:")
	s.send("\x03")
	s.waitFor("ssh prod-db exited: signal: interrupt", 1)

	// Still alive, and connecting again works.
	s.send("\r")
	s.waitFor("FAKESSH READY", 2)
	s.send("x\r")
	s.send("y\r")
	s.waitFor("ssh prod-db exited: exit status 3", 1)

	s.quit()
	if after := s.termios(); after != s.before {
		t.Errorf("terminal settings changed:\nbefore %+v\nafter  %+v", s.before, after)
	}
}

// Capsula handles signals itself (handleSignals); SIGTERM must still quit,
// cleanly, with the terminal given back.
func TestSigtermQuits(t *testing.T) {
	skipShort(t)
	t.Parallel()
	s := startSession(t, writeFakeSSH(t), handoffConfig)
	s.waitFor("prod-db", 1)
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-s.done:
		s.done <- err
		if err != nil {
			t.Fatalf("capsula exited with %v; screen:\n%s", err, tail(s.screen()))
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("capsula ignored SIGTERM; screen:\n%s", tail(s.screen()))
	}
	if after := s.termios(); after != s.before {
		t.Errorf("terminal settings changed:\nbefore %+v\nafter  %+v", s.before, after)
	}
}

// The real ssh, to a host that cannot resolve: no credentials are involved.
func TestHandoffWithRealSshToAnUnreachableHost(t *testing.T) {
	skipShort(t)
	t.Parallel()
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("no ssh on PATH")
	}
	s := startSession(t, ssh, "Host unreachable\n  HostName nosuchhost.invalid\n  BatchMode yes\n  ConnectTimeout 5\n")
	s.waitFor("unreachable", 1)
	s.send("\r")
	s.waitFor("ssh unreachable exited: exit status 255", 1)
	s.quit()
}

// Guard against the helpers above silently matching nothing.
func TestEscapeStripping(t *testing.T) {
	got := escapes.ReplaceAllString("\x1b[?1049h\x1b[2J\x1b[1;1Hab\x1b[38;2;95;215;192mc\x1b[0m\x1b]11;?\x07d", "")
	if got != "abcd" {
		t.Fatalf("got %q", got)
	}
	if compact(" a \r\n b ") != "ab" {
		t.Fatal("compact")
	}
}
