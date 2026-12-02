package sshconf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func loadText(t *testing.T, text string) *Set {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestMoveHost(t *testing.T) {
	cases := []struct {
		name, in, alias string
		delta           int
		want            string
	}{
		{
			name:  "label and separators",
			in:    "# my hosts\n\nHost a\n\tUser x\n\n# work\nHost b\n  HostName=b.example  # note\n\nHost c\n  Port 22\n",
			alias: "b", delta: -1,
			want: "# my hosts\n\n# work\nHost b\n  HostName=b.example  # note\n\nHost a\n\tUser x\n\nHost c\n  Port 22\n",
		},
		{
			name:  "down is the neighbour up",
			in:    "# my hosts\n\nHost a\n\tUser x\n\n# work\nHost b\n  HostName=b.example  # note\n\nHost c\n  Port 22\n",
			alias: "a", delta: 1,
			want: "# my hosts\n\n# work\nHost b\n  HostName=b.example  # note\n\nHost a\n\tUser x\n\nHost c\n  Port 22\n",
		},
		{
			name:  "last block without a final newline",
			in:    "Host a\n  User x\n\nHost b\n  User y",
			alias: "b", delta: -1,
			want: "Host b\n  User y\n\nHost a\n  User x",
		},
		{
			name:  "file header stays at the top",
			in:    "# ~/.ssh/config, by hand\n# second line\nHost a\n  User x\nHost b\n  User y\n",
			alias: "b", delta: -1,
			want: "# ~/.ssh/config, by hand\n# second line\nHost b\n  User y\nHost a\n  User x\n",
		},
		{
			name:  "indented comment stays with its block",
			in:    "Host a\n  User x\n  # about a\nHost b\n  User y\n",
			alias: "b", delta: -1,
			want: "Host b\n  User y\nHost a\n  User x\n  # about a\n",
		},
		{
			name:  "label of the first host after a blank",
			in:    "Compression yes\n\n# personal\nHost a\n  User x\n\n# work\nHost b\n  User y\n",
			alias: "a", delta: 1,
			want: "Compression yes\n\n# work\nHost b\n  User y\n\n# personal\nHost a\n  User x\n",
		},
		{
			name:  "CRLF",
			in:    "Host a\r\n  User x\r\nHost b\r\n  User y",
			alias: "a", delta: 1,
			want: "Host b\r\n  User y\r\nHost a\r\n  User x",
		},
		{
			name:  "middle of three, trailing comment of the last stays last",
			in:    "Host a\n  User x\n\nHost b\n  User y\n\nHost c\n  User z\n\n# end\n",
			alias: "c", delta: -1,
			want: "Host a\n  User x\n\nHost c\n  User z\n\n# end\n\nHost b\n  User y\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set := loadText(t, tc.in)
			if err := findHost(t, set, tc.alias).Move(tc.delta); err != nil {
				t.Fatal(err)
			}
			f := set.Files[0]
			if got := string(f.Bytes()); got != tc.want {
				t.Fatalf("got\n%q\nwant\n%q", got, tc.want)
			}
			if !f.Dirty() || !f.Editable() {
				t.Errorf("dirty %v, editable %v; want both", f.Dirty(), f.Editable())
			}
			// The file is still a sound basis for the next edit.
			b := findHost(t, set, tc.alias)
			if err := b.Update(b.Patterns, append(b.Params(), Param{Key: "Port", Value: "2200"})); err != nil {
				t.Fatalf("edit after move: %v", err)
			}
			if !strings.Contains(string(f.Bytes()), "Port 2200") {
				t.Errorf("edit after move lost:\n%q", f.Bytes())
			}
		})
	}
}

// A block with only a trailing comment after a blank line ("# end" above)
// carries it along when it moves; the case pins that rather than guessing
// which host a comment at the end of the file is about.

func TestMoveRefusals(t *testing.T) {
	cases := []struct {
		name, in, alias string
		delta           int
		want            string
	}{
		{"first", "Host a\nHost b\n", "a", -1, "already first"},
		{"last", "Host a\nHost b\n", "b", 1, "already last"},
		{"match in the way", "Host a\nMatch host web-*\n  Port 1\nHost b\n", "b", -1, "Match"},
		{"include in the block", "Host a\n  Include other.conf\nHost b\n", "b", -1, "Include"},
		{"include in the neighbour", "Host a\nHost b\n  Include other.conf\n", "a", 1, "Include"},
		{"two places", "Host a\nHost b\nHost c\n", "a", 2, "one place"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set := loadText(t, tc.in)
			err := findHost(t, set, tc.alias).Move(tc.delta)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one mentioning %q", err, tc.want)
			}
			if got := string(set.Files[0].Bytes()); got != tc.in || set.Files[0].Dirty() {
				t.Errorf("a refused move changed the file:\n%q", got)
			}
		})
	}
}

// Moving any host up and back down gives back the file byte for byte, on
// every fixture: the ugly ones are where a line-shuffling bug would show.
func TestMoveUpAndBackIsExact(t *testing.T) {
	names, err := filepath.Glob("testdata/*.conf")
	if err != nil {
		t.Fatal(err)
	}
	moved := 0
	for _, path := range names {
		name := filepath.Base(path)
		orig := string(loadCopy(t, name).Files[0].Bytes())
		for i := range loadCopy(t, name).Files[0].cfg.Hosts {
			set := loadCopy(t, name)
			f := set.Files[0]
			var b *Block
			for _, x := range set.Blocks() {
				if x.File == f && x.index == i {
					b = x
				}
			}
			if b.Kind != KindHost || b.Move(-1) != nil {
				continue
			}
			for _, x := range set.Blocks() {
				if x.File == f && x.index == i-1 {
					b = x
				}
			}
			if err := b.Move(1); err != nil {
				t.Fatalf("%s block %d: moved up but not back: %v", name, i, err)
			}
			if got := string(f.Bytes()); got != orig {
				t.Errorf("%s block %d: up and back down changed the file:\n%q\nwant\n%q", name, i, got, orig)
			}
			moved++
		}
	}
	if moved < 5 {
		t.Fatalf("only %d moves exercised; the fixtures should give more", moved)
	}
}

// The point of moving: ssh takes the first value it finds, so which of two
// overlapping blocks comes first decides the answer. Asked of ssh itself.
func TestMoveChangesWhatSshUses(t *testing.T) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("no ssh on PATH")
	}
	set := loadText(t, "Host *.example\n  User generic\n\nHost db.example\n  User dba\n")
	user := func() string {
		out, err := exec.Command(ssh, "-G", "-F", set.Files[0].Path, "db.example").Output()
		if err != nil {
			t.Fatalf("ssh -G: %v", err)
		}
		for _, l := range strings.Split(string(out), "\n") {
			if v, ok := strings.CutPrefix(l, "user "); ok {
				return v
			}
		}
		return ""
	}
	if got := user(); got != "generic" {
		t.Fatalf("before: user %q, want generic", got)
	}
	if err := findHost(t, set, "db.example").Move(-1); err != nil {
		t.Fatal(err)
	}
	if err := set.Save(); err != nil {
		t.Fatal(err)
	}
	if got := user(); got != "dba" {
		t.Fatalf("after moving db.example up: user %q, want dba", got)
	}
}

// An interface saves in the background: the bytes are copied out, written
// elsewhere, and marked saved when the write reports back. An edit made in
// between must stay unsaved, or quitting would silently drop it.
func TestEditDuringSaveStaysUnsaved(t *testing.T) {
	set := loadText(t, "Host a\n  User x\nHost b\n  User y\n")
	if err := findHost(t, set, "b").Move(-1); err != nil {
		t.Fatal(err)
	}
	snap := set.Snapshot()
	first := string(set.Files[0].Bytes())

	if err := findHost(t, set, "b").Move(1); err != nil { // the edit in between
		t.Fatal(err)
	}
	written, err := snap.Write()
	if err != nil {
		t.Fatal(err)
	}
	set.MarkSaved(written)

	if !set.Dirty() {
		t.Error("an edit made during the save was marked saved")
	}
	disk, _ := os.ReadFile(set.Files[0].Path)
	if string(disk) != first {
		t.Errorf("disk has %q, want the snapshot %q", disk, first)
	}

	// Saving again with nothing in between does clear it.
	written, err = set.Snapshot().Write()
	if err != nil {
		t.Fatal(err)
	}
	set.MarkSaved(written)
	if set.Dirty() {
		t.Error("still unsaved after a save with no edit in between")
	}
}
