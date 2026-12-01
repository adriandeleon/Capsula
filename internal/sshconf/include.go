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
// lexes it as OpenSSH does (see lexDirective).
func parseIncludeLine(line string) (*includeNode, bool) {
	d, ok := lexDirective(line)
	if !ok || !strings.EqualFold(d.Key, "include") {
		return nil, false
	}
	return &includeNode{Value: d.Value, Args: d.Args, Comment: d.Comment, raw: line}, true
}

// decode parses raw with ssh_config for block structure only. Include lines
// are kept away from it entirely, and every keyword node it produces is
// replaced by one lexed from the raw line as OpenSSH would read it.
func decode(raw []byte) (*ssh_config.Config, error) {
	lines := splitLines(raw)
	includes := map[int]*includeNode{} // by line index
	var masked strings.Builder
	masked.Grow(len(raw) + 8)
	for i, l := range lines {
		if n, ok := parseIncludeLine(l); ok {
			n.pos = ssh_config.Position{Line: i + 1, Col: len(indentOf(l)) + 1}
			includes[i] = n
			masked.WriteByte('#')
		}
		// ssh_config needs one node per line (see restoreNodes), and two line
		// shapes break that. It emits an extra Empty node for every CRLF line
		// ending, and none at all for a whitespace-only last line with no
		// newline. So it is given LF endings and a terminated last line. Only
		// its view changes: the raw lines Capsula writes back keep their bytes.
		masked.WriteString(strings.TrimRight(l, "\r\n"))
		masked.WriteByte('\n')
	}

	cfg, err := ssh_config.DecodeBytes([]byte(masked.String()))
	if err != nil {
		return nil, err
	}
	restoreNodes(cfg, lines, includes)
	return cfg, nil
}

// restoreNodes swaps each masked Include line's Empty node for its
// includeNode, and each KV node for a kvNode lexed from its own line.
//
// Nodes are found structurally, by the invariant splicing relies on: within a
// block, node k is the k-th line after the header. ssh_config's own positions
// cannot be used, because after a CRLF comment line it reports the next
// comment on the same line number.
//
// A file whose spans and nodes disagree is read-only (checkAlignment), but its
// includes must still be followed and its values shown. There nodes are
// matched in file order instead: masked comments by their exact text, and
// keyword nodes against keyword lines when the two sequences agree key by key.
// A user's own comment with the same text as a masked Include could take its
// match, which can only swap two lines that read the same.
func restoreNodes(cfg *ssh_config.Config, lines []string, includes map[int]*includeNode) {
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
			for k, node := range h.Nodes {
				if n, ok := includes[first+k]; ok {
					h.Nodes[k] = n
				} else if n := lexedKV(node, lines[first+k], first+k); n != nil {
					h.Nodes[k] = n
				}
			}
		}
		return
	}

	// Unaligned: Includes first, by text, in file order.
	var order []int
	for i := range lines {
		if _, ok := includes[i]; ok {
			order = append(order, i)
		}
	}
	next := 0
	for _, h := range cfg.Hosts {
		for k, node := range h.Nodes {
			if next == len(order) {
				break
			}
			if e, ok := node.(*ssh_config.Empty); ok && e.Comment == strings.TrimRight(lines[order[next]], "\r\n") {
				h.Nodes[k] = includes[order[next]]
				next++
			}
		}
	}

	// Then keyword nodes against keyword lines, all or nothing.
	var kvLines []int
	for i, l := range lines {
		if _, inc := includes[i]; inc || isBlockHeader(l) {
			continue
		}
		if _, ok := lexDirective(l); ok {
			kvLines = append(kvLines, i)
		}
	}
	type slot struct {
		h *ssh_config.Host
		k int
	}
	var slots []slot
	for _, h := range cfg.Hosts {
		for k, node := range h.Nodes {
			if _, ok := node.(*ssh_config.KV); ok {
				slots = append(slots, slot{h, k})
			}
		}
	}
	if len(slots) != len(kvLines) {
		return
	}
	repl := make([]*kvNode, len(slots))
	for j, s := range slots {
		if repl[j] = lexedKV(s.h.Nodes[s.k], lines[kvLines[j]], kvLines[j]); repl[j] == nil {
			return
		}
	}
	for j, s := range slots {
		s.h.Nodes[s.k] = repl[j]
	}
}

// lexedKV returns a kvNode for line if node is ssh_config's KV for the same
// keyword, or nil.
func lexedKV(node ssh_config.Node, line string, index int) *kvNode {
	kv, ok := node.(*ssh_config.KV)
	if !ok {
		return nil
	}
	d, ok := lexDirective(line)
	if !ok || !strings.EqualFold(d.Key, kv.Key) {
		return nil
	}
	return &kvNode{
		directive: d,
		raw:       line,
		pos:       ssh_config.Position{Line: index + 1, Col: len(indentOf(line)) + 1},
	}
}
