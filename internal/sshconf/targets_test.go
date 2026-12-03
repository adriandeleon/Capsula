package sshconf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Only files ssh reads for every connection are offered: those included from
// the top of the root or of another such file, never from inside a Host or
// Match block.
func TestAddTargets(t *testing.T) {
	dir := fakeSSHDir(t)
	writeFiles(t, dir, map[string]string{
		"config": "Include top.conf # shared\nInclude\tnone-*.conf\n\n" +
			"Host web\n  Include in-host.conf\n\nMatch host db\n  Include in-match.conf\n",
		"top.conf":      "Include nested.conf\nHost t\n",
		"nested.conf":   "Host n\n  Include deep-in-host.conf\n",
		"in-host.conf":  "Include from-conditional.conf\nHost h\n",
		"in-match.conf": "Host m\n",
		// Reached only through in-host.conf, so conditional too.
		"from-conditional.conf": "Host fc\n",
		"deep-in-host.conf":     "Host d\n",
	})
	set, err := Load(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range set.AddTargets(set.Files[0]) {
		got = append(got, filepath.Base(f.Path))
	}
	want := []string{"config", "top.conf", "nested.conf"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("targets %v, want %v", got, want)
	}

	if set.AddTargets(nil) != nil {
		t.Error("no root, no targets")
	}
}

// A config that does not exist yet has only itself to offer.
func TestAddTargetsOfANewConfig(t *testing.T) {
	dir := fakeSSHDir(t)
	set, err := Load(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	root := set.EnsureFile(filepath.Join(dir, "config"))
	if got := set.AddTargets(root); len(got) != 1 || got[0] != root {
		t.Errorf("targets %v, want just the root", got)
	}
}

// A host added to an included file is one ssh uses: the point of offering the
// file. Asked of ssh, with an absolute Include path, since ssh finds ~/.ssh
// from the password database rather than $HOME.
func TestHostAddedToAnIncludedFileIsReadBySsh(t *testing.T) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("no ssh on PATH")
	}
	dir := t.TempDir()
	inc := filepath.Join(dir, "work.conf")
	writeFiles(t, dir, map[string]string{
		"config":    "Include " + inc + "\n\nHost home\n  HostName home.example\n",
		"work.conf": "Host old\n  HostName old.example",
	})
	set, err := Load(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	targets := set.AddTargets(set.Files[0])
	if len(targets) != 2 || targets[1].Path != inc {
		t.Fatalf("targets %v", targets)
	}
	if _, err := set.AddHost(targets[1], []string{"new"}, []Param{{Key: "HostName", Value: "new.example"}}); err != nil {
		t.Fatal(err)
	}
	if err := set.Save(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config")); !strings.HasPrefix(string(b), "Include ") || strings.Contains(string(b), "new") {
		t.Errorf("root config changed:\n%s", b)
	}
	out, err := exec.Command(ssh, "-G", "-F", filepath.Join(dir, "config"), "new").Output()
	if err != nil {
		t.Fatalf("ssh -G: %v", err)
	}
	if !strings.Contains(string(out), "\nhostname new.example\n") {
		t.Errorf("ssh does not see the new host:\n%s", out)
	}
}
