//go:build linux || darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// editFixture is hand-written in the ways a real ~/.ssh/config is: tabs and
// spaces, "=" separators, a comment after a Host line, a quoted value,
// keywords the form does not manage, and no newline at the end.
const editFixture = "# hand-written; Capsula must leave this alone\n" +
	"Host *\n" +
	"\tServerAliveInterval 30\n" +
	"\n" +
	"Host web  # front end\n" +
	"\tHostName=web.internal\n" +
	"\tUser deploy\n" +
	"\tControlMaster auto\n" +
	"\n" +
	"Host db db.alias\n" +
	"    HostName 10.0.0.5\n" +
	"    User\t\"postgres\"\n" +
	"    # keep this\n" +
	"    Port 5432\n" +
	"    SetEnv FOO=bar"

func (s *session) configPath() string { return filepath.Join(s.dir, "config") }

func (s *session) config() string {
	s.t.Helper()
	b, err := os.ReadFile(s.configPath())
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

// step presses keys and waits for want to be drawn once more than it had
// been. huh moves between fields by command, not inside Update, so a key sent
// before the move has been drawn can land in the field being left.
//
// want must be something drawn only once the keys have taken effect, not
// merely something on screen. The renderer redraws whole lines, and a list
// row shares its line with the detail pane: when an ssh -G answer arrives
// late, every row beside it is printed again. Waiting for a row's text then
// returns before the key was handled, and the next key arrives with it,
// which Bubble Tea reads as one key ("jK") that matches nothing. Use the
// selected row (selected), a status line, or a form's focused field.
func (s *session) step(keys, want string) {
	s.t.Helper()
	n := strings.Count(compact(s.screen()), compact(want))
	s.send(keys)
	s.waitFor(want, n+1)
}

// selected is how a list row reads once it is selected: its description with
// the selection bar in front, which no other row or pane draws.
func selected(desc string) string { return "│ " + desc }

func TestEditThroughTheTerminal(t *testing.T) {
	skipShort(t)
	t.Parallel()
	s := startSession(t, writeFakeSSH(t), editFixture)
	s.waitFor("10.0.0.5", 1)

	// One key per step: Bubble Tea v1 reads "jje" sent together as a single
	// key, which matches no binding.
	s.step("j", selected("web.internal"))
	s.step("j", selected("10.0.0.5"))
	s.step("e", "Edit db")
	s.step("\r", "┃ HostName")
	s.step("\r", "┃ User")
	s.send("\x15admin") // ctrl+u clears the field
	s.step("\r", "┃ Port")
	s.step("\r", "┃ IdentityFile")
	s.step("\r", "┃ ProxyJump")
	s.step("\r", "press s to save")
	s.step("s", "saved ~/config")

	// Exactly one line changes; the tab separator goes with it, since the
	// line is re-rendered. Everything else, the missing final newline
	// included, is the file as written.
	want := strings.Replace(editFixture, "    User\t\"postgres\"\n", "    User admin\n", 1)
	if got := s.config(); got != want {
		t.Errorf("written:\n%q\nwant:\n%q", got, want)
	}
	if bak, err := os.ReadFile(s.configPath() + ".capsula.bak"); err != nil || string(bak) != editFixture {
		t.Errorf("backup should hold the file as it was (err %v):\n%q", err, bak)
	}
	if fi, err := os.Stat(s.configPath()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("config mode: %v %v, want 0600", fi.Mode(), err)
	}
	s.quit()
}

func TestAddThenDeleteThroughTheTerminal(t *testing.T) {
	skipShort(t)
	t.Parallel()
	s := startSession(t, writeFakeSSH(t), editFixture)
	s.waitFor("10.0.0.5", 1)

	s.step("a", "New host")
	s.send("staging")
	s.step("\r", "┃ HostName")
	s.send("10.1.2.3")
	s.step("\r", "┃ User")
	s.send("ops")
	s.step("\r", "┃ Port")
	s.send("2222")
	s.step("\r", "┃ IdentityFile")
	s.step("\r", "┃ ProxyJump")
	s.send("web")
	s.step("\r", "press s to save")
	s.step("s", "saved ~/config")

	// The old last line gains the newline it lacked; nothing else before
	// the new block changes. What the block says is ssh's to judge.
	added := s.config()
	if !strings.HasPrefix(added, editFixture+"\n") || !strings.Contains(added, "Host staging") {
		t.Fatalf("after adding:\n%q", added)
	}
	if ssh, err := exec.LookPath("ssh"); err == nil {
		out, err := exec.Command(ssh, "-G", "-F", s.configPath(), "staging").Output()
		if err != nil {
			t.Fatalf("ssh -G: %v", err)
		}
		for _, line := range []string{"hostname 10.1.2.3", "user ops", "port 2222", "proxyjump web"} {
			if !strings.Contains("\n"+string(out), "\n"+line+"\n") {
				t.Errorf("ssh -G staging lacks %q:\n%s", line, out)
			}
		}
	}

	s.step("d", "Delete staging")
	s.step("y", "deleted staging")
	s.step("s", "saved ~/config")
	// Back to the original, but for that newline: the add asked for it, and
	// ssh reads the file the same either way.
	if got := s.config(); got != editFixture+"\n" {
		t.Errorf("after deleting:\n%q\nwant:\n%q", got, editFixture+"\n")
	}
	s.quit()
}

// K moves db above web. The two blocks trade places with their bytes intact;
// the blank line between them stays between them, and the file still ends
// without a newline.
func TestMoveThroughTheTerminal(t *testing.T) {
	skipShort(t)
	t.Parallel()
	s := startSession(t, writeFakeSSH(t), editFixture)
	s.waitFor("10.0.0.5", 1)

	s.step("j", selected("web.internal"))
	s.step("j", selected("10.0.0.5"))
	s.step("K", "moved db db.alias up")
	s.step("s", "saved ~/config")

	want := "# hand-written; Capsula must leave this alone\n" +
		"Host *\n" +
		"\tServerAliveInterval 30\n" +
		"\n" +
		"Host db db.alias\n" +
		"    HostName 10.0.0.5\n" +
		"    User\t\"postgres\"\n" +
		"    # keep this\n" +
		"    Port 5432\n" +
		"    SetEnv FOO=bar\n" +
		"\n" +
		"Host web  # front end\n" +
		"\tHostName=web.internal\n" +
		"\tUser deploy\n" +
		"\tControlMaster auto"
	if got := s.config(); got != want {
		t.Errorf("after moving db up:\n%q\nwant:\n%q", got, want)
	}
	s.quit()
}

// g edits the keywords above the first Host line. The fixture has only its
// header comment there, so the new default goes under it, with a blank line
// to keep it from reading as part of Host *; and ssh then uses it over the
// host's own value, which is what the form warns about.
func TestEditDefaultsThroughTheTerminal(t *testing.T) {
	skipShort(t)
	t.Parallel()
	s := startSession(t, writeFakeSSH(t), editFixture)
	s.waitFor("10.0.0.5", 1)

	s.step("g", "Edit defaults in config")
	s.send("ops")
	s.step("\r", "┃ Port")
	s.step("\r", "┃ IdentityFile")
	s.step("\r", "┃ IdentitiesOnly")
	s.send("yes")
	s.step("\r", "┃ ServerAliveInterval")
	s.step("\r", "press s to save")
	s.step("s", "saved ~/config")

	want := strings.Replace(editFixture, "alone\n", "alone\nUser ops\nIdentitiesOnly yes\n\n", 1)
	if got := s.config(); got != want {
		t.Errorf("written:\n%q\nwant:\n%q", got, want)
	}
	if ssh, err := exec.LookPath("ssh"); err == nil {
		out, err := exec.Command(ssh, "-G", "-F", s.configPath(), "db").Output()
		if err != nil {
			t.Fatalf("ssh -G: %v", err)
		}
		if !strings.Contains(string(out), "\nuser ops\n") {
			t.Errorf("ssh -G db should use the default over the host's own User:\n%s", out)
		}
	}
	s.quit()
}

// With a config that includes another file from its top, the add form asks
// which file the host goes into, and the host is written there and nowhere
// else. $HOME is the session's directory, so "~/" is too.
func TestAddToAnIncludedFileThroughTheTerminal(t *testing.T) {
	skipShort(t)
	t.Parallel()
	const root = "Include ~/conf.d/work.conf\n\nHost web\n  HostName web.internal\n"
	const work = "Host old\n\tHostName old.internal"
	s := startSessionWith(t, writeFakeSSH(t), map[string]string{"config": root, "conf.d/work.conf": work})
	s.waitFor("web.internal", 1)

	s.step("a", "┃ File")
	s.step("j", "> conf.d/work.conf")
	s.step("\r", "┃ Host")
	s.send("new")
	s.step("\r", "┃ HostName")
	s.send("new.internal")
	s.step("\r", "┃ User")
	s.step("\r", "┃ Port")
	s.step("\r", "┃ IdentityFile")
	s.step("\r", "┃ ProxyJump")
	s.step("\r", "added new to conf.d/work.conf")
	s.step("s", "saved ~/config")

	if got := s.config(); got != root {
		t.Errorf("root config changed:\n%q", got)
	}
	b, err := os.ReadFile(filepath.Join(s.dir, "conf.d", "work.conf"))
	if err != nil {
		t.Fatal(err)
	}
	// Tab indentation is the file's own style, and new lines follow it.
	if want := work + "\n\nHost new\n\tHostName new.internal\n"; string(b) != want {
		t.Errorf("work.conf:\n%q\nwant:\n%q", b, want)
	}
	s.quit()
}

func TestQuitWithUnsavedChangesAsks(t *testing.T) {
	skipShort(t)
	t.Parallel()
	s := startSession(t, writeFakeSSH(t), editFixture)
	s.waitFor("10.0.0.5", 1)

	s.step("j", selected("web.internal"))
	s.step("d", "Delete web")
	s.step("y", "deleted web")

	s.step("q", "Discard unsaved changes and quit?")
	s.step("n", "deleted web") // the footer again: back to the list, still running
	s.step("q", "Discard unsaved changes and quit?")
	s.send("y")
	select {
	case err := <-s.done:
		s.done <- err
		if err != nil {
			t.Fatalf("capsula exited with %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("capsula did not quit; screen:\n%s", tail(s.screen()))
	}
	if got := s.config(); got != editFixture {
		t.Errorf("discarded changes were written:\n%q", got)
	}
	if _, err := os.Stat(s.configPath() + ".capsula.bak"); !os.IsNotExist(err) {
		t.Errorf("no save, so no backup; stat: %v", err)
	}
}
