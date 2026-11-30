package sshconf

import (
	"strings"

	"github.com/kevinburke/ssh_config"
)

// Include lines are lexed here, never by ssh_config.
//
// ssh_config resolves an Include while it parses. It splits the arguments on
// single spaces, so a trailing space, two spaces between paths or a trailing
// "# comment" yields an empty argument. That resolves to ~/.ssh itself, and
// reading a directory fails the whole parse. It also resolves relative paths
// against the real ~/.ssh whatever file is being parsed, and reads and parses
// whatever it finds there.
//
// Capsula follows includes itself (Set.load), so the library's resolution is
// pure liability. Before decoding, every Include line is turned into a comment,
// which the library records as an Empty node on the same line without any I/O.
// decode then swaps each such node for an includeNode. One node per line still
// holds, so checkAlignment and splicing are unaffected.

// includeNode is an Include directive as written. It implements
// ssh_config.Node so it can sit in a block's node list where the library would
// have put its own Include.
type includeNode struct {
	// Value is the argument text exactly as written, quotes included, without
	// the keyword, the separator or a trailing comment.
	Value string
	// Args are the paths, unquoted.
	Args []string
	// Comment is the text after "#", as ssh_config reports a KV's comment.
	Comment string
	raw     string
	pos     ssh_config.Position
}

func (n *includeNode) Pos() ssh_config.Position { return n.pos }

func (n *includeNode) String() string { return strings.TrimRight(n.raw, "\r\n") }

// parseIncludeLine reports whether line is an Include directive and, if so,
// lexes it the way OpenSSH does: the keyword ends at whitespace or "=",
// arguments are whitespace-separated with single or double quotes grouping,
// and "#" starts a comment only at the start of an argument outside quotes.
func parseIncludeLine(line string) (*includeNode, bool) {
	body := strings.TrimRight(line, "\r\n")
	t := strings.TrimLeft(body, " \t")
	end := strings.IndexAny(t, " \t=")
	if end < 0 {
		end = len(t)
	}
	if !strings.EqualFold(t[:end], "include") {
		return nil, false
	}
	rest := strings.TrimLeft(t[end:], " \t")
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimLeft(rest[1:], " \t")
	}

	n := &includeNode{raw: line}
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
			n.Comment = rest[i+1:]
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
		n.Args = append(n.Args, arg.String())
		valueEnd = i
	}
	n.Value = rest[:valueEnd]
	return n, true
}

// decode parses raw with ssh_config, keeping Include lines away from it.
func decode(raw []byte) (*ssh_config.Config, error) {
	lines := splitLines(raw)
	includes := map[int]*includeNode{} // by line index
	var order []int
	var masked strings.Builder
	masked.Grow(len(raw) + 8)
	for i, l := range lines {
		if n, ok := parseIncludeLine(l); ok {
			n.pos = ssh_config.Position{Line: i + 1, Col: len(indentOf(l)) + 1}
			includes[i] = n
			order = append(order, i)
			masked.WriteByte('#')
		}
		masked.WriteString(l)
	}

	cfg, err := ssh_config.DecodeBytes([]byte(masked.String()))
	if err != nil {
		return nil, err
	}
	if len(includes) > 0 {
		restoreIncludes(cfg, lines, includes, order)
	}
	return cfg, nil
}

// restoreIncludes swaps the Empty node each masked line produced for its
// includeNode.
//
// The node is found structurally, by the invariant splicing relies on: within
// a block, node k is the k-th line after the header. ssh_config's own
// positions cannot be used, because after a CRLF comment line it reports the
// next comment on the same line number.
//
// A file whose spans and nodes disagree is read-only (checkAlignment), but its
// includes must still be followed. There the masked comments are matched in
// file order by their exact text. A user's own comment with identical text
// could take the match, which can only swap two lines that read the same.
func restoreIncludes(cfg *ssh_config.Config, lines []string, includes map[int]*includeNode, order []int) {
	spans := blockSpans(lines)
	aligned := len(spans) == len(cfg.Hosts)
	for i := 0; aligned && i < len(spans); i++ {
		body := spans[i][1] - spans[i][0]
		if i > 0 {
			body--
		}
		aligned = body == len(cfg.Hosts[i].Nodes)
	}
	if aligned {
		for i, h := range cfg.Hosts {
			first := spans[i][0]
			if i > 0 {
				first++
			}
			for k := range h.Nodes {
				if n, ok := includes[first+k]; ok {
					h.Nodes[k] = n
				}
			}
		}
		return
	}

	next := 0
	for _, h := range cfg.Hosts {
		for k, node := range h.Nodes {
			if next == len(order) {
				return
			}
			e, ok := node.(*ssh_config.Empty)
			if !ok {
				continue
			}
			want := strings.TrimRight(lines[order[next]], "\r\n")
			if e.Comment == want {
				h.Nodes[k] = includes[order[next]]
				next++
			}
		}
	}
}
