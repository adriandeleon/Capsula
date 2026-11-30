package sshconf

import (
	"strings"

	"github.com/kevinburke/ssh_config"
)

// Keyword lines are lexed here, following OpenSSH, not by ssh_config.
//
// ssh_config ends a value at the first "#" anywhere, so "User deploy#tight"
// reads as User=deploy with a comment. OpenSSH starts a comment only at a "#"
// that begins an argument outside quotes, so ssh reads "deploy#tight". The
// command keywords take the raw rest of the line, so "ProxyCommand nc %h %p
// # x" passes "# x" to the shell as part of the command. Both rules were
// checked against ssh -G (OpenSSH 10.0).
//
// ssh_config still decides the block structure. decode then swaps each KV node
// it produced for a kvNode lexed from the same raw line, so what Capsula shows
// and compares is what ssh will read.

// commandKeywords take the rest of the line verbatim, comments included.
var commandKeywords = map[string]bool{
	"proxycommand":      true,
	"localcommand":      true,
	"remotecommand":     true,
	"knownhostscommand": true,
}

// directive is one keyword line as OpenSSH reads it.
type directive struct {
	// Key is the keyword as written.
	Key string
	// Value is the argument text exactly as written, quotes included, without
	// the separator or a trailing comment.
	Value string
	// Args are the arguments, unquoted. Unset for command keywords.
	Args []string
	// Comment is the text after "#", as ssh_config reports a comment.
	Comment string
}

// lexDirective lexes a keyword line. It reports false for blank and comment
// lines. The keyword ends at whitespace or "="; the separator is whitespace,
// an "=", or both.
func lexDirective(line string) (directive, bool) {
	body := strings.TrimRight(line, "\r\n")
	t := strings.TrimLeft(body, " \t")
	if t == "" || t[0] == '#' {
		return directive{}, false
	}
	end := strings.IndexAny(t, " \t=")
	if end < 0 {
		end = len(t)
	}
	d := directive{Key: t[:end]}
	rest := strings.TrimLeft(t[end:], " \t")
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimLeft(rest[1:], " \t")
	}

	if commandKeywords[strings.ToLower(d.Key)] {
		d.Value = strings.TrimRight(rest, " \t")
		return d, true
	}

	i := 0
	valueEnd := 0
	for i < len(rest) {
		for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
			i++
		}
		if i >= len(rest) {
			break
		}
		if rest[i] == '#' {
			d.Comment = rest[i+1:]
			break
		}
		var arg strings.Builder
		var quote byte
	scan:
		for i < len(rest) {
			c := rest[i]
			switch {
			case quote != 0 && c == quote:
				quote = 0
			case quote != 0:
				arg.WriteByte(c)
			case c == '"' || c == '\'':
				quote = c
			case c == ' ' || c == '\t':
				break scan
			default:
				arg.WriteByte(c)
			}
			i++
		}
		d.Args = append(d.Args, arg.String())
		valueEnd = i
	}
	d.Value = rest[:valueEnd]
	return d, true
}

// kvNode is a keyword line as OpenSSH reads it. It implements ssh_config.Node
// so it can replace the library's KV in a block's node list.
type kvNode struct {
	directive
	raw string
	pos ssh_config.Position
}

func (n *kvNode) Pos() ssh_config.Position { return n.pos }

func (n *kvNode) String() string { return strings.TrimRight(n.raw, "\r\n") }

// keyword returns a keyword node's key, value and comment as written, or false
// for any other node. ssh_config's KV only survives in a file whose lines and
// nodes could not be matched up, which is read-only.
func keyword(n ssh_config.Node) (key, value, comment string, ok bool) {
	switch v := n.(type) {
	case *kvNode:
		return v.Key, v.Value, v.Comment, true
	case *ssh_config.KV:
		return v.Key, renderedValue(v), v.Comment, true
	}
	return "", "", "", false
}
