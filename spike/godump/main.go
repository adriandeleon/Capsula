// Command godump is the Go side of the Java spike's differential test.
//
// It loads a config through internal/sshconf, prints what the parser sees,
// applies an edit script, and prints the resulting bytes, all as JSON. The
// Java spike has an identical tool (DiffDump); spike/java/difftest.sh runs both
// over the same inputs and compares the output.
//
// Usage: godump <config> [script]
//
// Script lines (blank lines and # comments ignored):
//
//	set    <alias> <Key> <value...>   set first <Key> param (append if absent), Update
//	unset  <alias> <Key>              drop first <Key> param, Update
//	rename <alias> <pattern...>       Update with new patterns, same params
//	merge  <alias> <Key>=<value>...   the edit-form path: MergeParams then Update
//	add    <pattern> [<Key>=<value>...]  AddHost to the root file
//	delete <alias>
//
// <alias> is a host alias, or @global for the root file's preamble.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/adriandeleon/Capsula/internal/sshconf"
)

// managed mirrors managedKeys in internal/ui/form.go.
var managed = []string{"HostName", "User", "Port", "IdentityFile", "ProxyJump"}

type param struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Comment string `json:"comment"`
}

type block struct {
	File     string   `json:"file"`
	Kind     string   `json:"kind"`
	Patterns []string `json:"patterns"`
	Params   []param  `json:"params"`
}

type file struct {
	Name     string `json:"name"`
	Editable bool   `json:"editable"`
	Bytes    string `json:"bytes"`
}

type out struct {
	LoadError   bool     `json:"loadError"`
	Before      []block  `json:"before"`
	Ops         []string `json:"ops"`
	After       []block  `json:"after"`
	Files       []file   `json:"files"`
	FinalParsed []block  `json:"finalParsed"`
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: godump <config> [script]")
		os.Exit(2)
	}
	root := os.Args[1]
	base := filepath.Dir(root)
	var o out
	set, err := sshconf.Load(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		o.LoadError = true
		emit(o)
		return
	}
	o.Before = dump(set, base)
	if len(os.Args) > 2 {
		o.Ops = run(set, os.Args[2])
	}
	o.Ops = nonNil(o.Ops)
	o.After = dump(set, base)
	for _, f := range set.Files {
		o.Files = append(o.Files, file{Name: rel(base, f.Path), Editable: f.Editable(), Bytes: string(f.Bytes())})
	}
	// Re-load the final bytes from scratch: the in-memory view after edits must
	// equal what a fresh parse of the written file says.
	if len(set.Files) > 0 {
		tmp, _ := os.CreateTemp("", "godump-*")
		tmp.Write(set.Files[0].Bytes())
		tmp.Close()
		defer os.Remove(tmp.Name())
		if again, err := sshconf.Load(tmp.Name()); err == nil {
			o.FinalParsed = dump(&sshconf.Set{Files: again.Files[:1]}, filepath.Dir(tmp.Name()))
			for i := range o.FinalParsed {
				o.FinalParsed[i].File = rel(base, set.Files[0].Path)
			}
		}
	}
	emit(o)
}

func emit(o out) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	_ = enc.Encode(o)
}

func rel(base, p string) string {
	r, err := filepath.Rel(base, p)
	if err != nil {
		return p
	}
	return r
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func dump(set *sshconf.Set, base string) []block {
	res := []block{}
	for _, b := range set.Blocks() {
		bl := block{File: rel(base, b.File.Path), Kind: b.Kind.String(), Patterns: nonNil(b.Patterns), Params: []param{}}
		for _, p := range b.Params() {
			bl.Params = append(bl.Params, param{p.Key, p.Value, p.Comment})
		}
		res = append(res, bl)
	}
	return res
}

func find(set *sshconf.Set, alias string) *sshconf.Block {
	for _, b := range set.Blocks() {
		if alias == "@global" && b.Kind == sshconf.KindGlobal && b.File == set.Files[0] {
			return b
		}
		if b.Kind == sshconf.KindHost && b.Alias() == alias {
			return b
		}
	}
	return nil
}

func kvs(args []string) map[string]string {
	m := map[string]string{}
	for _, a := range args {
		k, v, _ := strings.Cut(a, "=")
		m[k] = v
	}
	return m
}

func run(set *sshconf.Set, script string) []string {
	fh, err := os.Open(script)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	defer fh.Close()
	var res []string
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		res = append(res, result(apply(set, f)))
	}
	return res
}

func result(err error) string {
	if err != nil {
		fmt.Fprintln(os.Stderr, "op error:", err)
		return "err"
	}
	return "ok"
}

func apply(set *sshconf.Set, f []string) error {
	op := f[0]
	if op == "add" {
		if len(set.Files) == 0 {
			return fmt.Errorf("no file")
		}
		var ps []sshconf.Param
		for _, a := range f[2:] {
			k, v, _ := strings.Cut(a, "=")
			ps = append(ps, sshconf.Param{Key: k, Value: v})
		}
		_, err := set.AddHost(set.Files[0], []string{f[1]}, ps)
		return err
	}
	b := find(set, f[1])
	if b == nil {
		return fmt.Errorf("no such block")
	}
	switch op {
	case "set":
		ps := b.Params()
		val := strings.Join(f[3:], " ")
		done := false
		for i := range ps {
			if strings.EqualFold(ps[i].Key, f[2]) {
				ps[i].Value = val
				done = true
				break
			}
		}
		if !done {
			ps = append(ps, sshconf.Param{Key: f[2], Value: val})
		}
		return b.Update(b.Patterns, ps)
	case "unset":
		ps := b.Params()
		for i := range ps {
			if strings.EqualFold(ps[i].Key, f[2]) {
				ps = append(ps[:i], ps[i+1:]...)
				break
			}
		}
		return b.Update(b.Patterns, ps)
	case "rename":
		return b.Update(f[2:], b.Params())
	case "merge":
		return b.Update(b.Patterns, sshconf.MergeParams(b.Params(), kvs(f[2:]), managed))
	case "delete":
		return b.Delete()
	}
	return fmt.Errorf("unknown op %q", op)
}
