package sshconf

import (
	"errors"
	"fmt"
	"strings"
)

// Move swaps a Host block with the Host block next to it in the same file:
// delta -1 moves it up, +1 down. Order is meaning in ssh_config (the first
// value for each keyword wins), so this is how a user decides which of two
// overlapping blocks takes precedence.
//
// What moves is the block and the comment lines directly above its header,
// with no blank line between: that is how people label a host ("# work").
// Blank lines stay where they are, so the file keeps its spacing. Everything
// that moves keeps its bytes; the only lines that can change are at the end
// of the file, where a block that was last without a final newline gains one
// once something follows it, and the new last line loses its newline, so the
// file ends the way it did.
//
// Refused: moving past the defaults or a Match block (a Match can apply to
// any host, and Capsula never reorders what it cannot show), moving across
// files, and moving a block that contains an Include, which would change
// which files are read and in what order.
func (b *Block) Move(delta int) error {
	if delta != -1 && delta != 1 {
		return fmt.Errorf("move by %d: only one place at a time", delta)
	}
	f := b.File
	if !f.aligned {
		return errReadOnly
	}
	if b.Kind != KindHost {
		return errors.New("only Host blocks can be moved")
	}
	j := b.index + delta
	if j < 1 || j >= len(f.cfg.Hosts) {
		if delta < 0 {
			return fmt.Errorf("%s is already first in %s", b.Title(), f.Path)
		}
		return fmt.Errorf("%s is already last in %s", b.Title(), f.Path)
	}
	switch kindOf(f.cfg.Hosts[j]) {
	case KindMatch:
		return errors.New("a Match block is in the way; Capsula does not move hosts past one")
	case KindGlobal:
		return errors.New("only Host blocks can be moved")
	}
	for _, k := range []int{b.index, j} {
		if hasInclude(f, k) {
			return errors.New("a host with an Include line cannot be moved: that would change which files ssh reads, and when")
		}
	}

	lo := min(b.index, j)
	lines := f.swapAdjacent(lo)

	// Re-read the whole file from its new lines, the same way it was loaded,
	// and accept the result only if it is the same blocks in the new order.
	cfg, err := decode([]byte(strings.Join(lines, "")))
	if err != nil {
		return fmt.Errorf("moved file does not parse: %w", err)
	}
	moved := &File{Path: f.Path, cfg: cfg, lines: lines, spans: blockSpans(lines), eol: f.eol}
	moved.aligned = checkAlignment(moved)
	if !moved.aligned || len(moved.cfg.Hosts) != len(f.cfg.Hosts) {
		return errors.New("moved file does not line up with its blocks; nothing changed")
	}
	for k := 1; k < len(f.cfg.Hosts); k++ { // 0 is the preamble, which has no header
		want := k
		switch k {
		case lo:
			want = lo + 1
		case lo + 1:
			want = lo
		}
		if headerOf(f, want) != headerOf(moved, k) {
			return errors.New("blocks are not where the move put them; nothing changed")
		}
	}

	f.cfg, f.lines, f.spans, f.aligned = moved.cfg, moved.lines, moved.spans, true
	f.dirty = true
	return nil
}

var errReadOnly = errors.New("this file could not be verified and is read-only")

func hasInclude(f *File, k int) bool {
	for _, n := range f.cfg.Hosts[k].Nodes {
		if _, ok := n.(*includeNode); ok {
			return true
		}
	}
	return false
}

// headerOf is block k's header line without its terminator.
func headerOf(f *File, k int) string {
	return strings.TrimRight(f.lines[f.spans[k][0]], "\r\n")
}

// swapAdjacent returns f's lines with Host blocks lo and lo+1 swapped.
//
// Laid out, the two blocks are
//
//	lead(lo) body(lo) sep(lo) lead(hi) body(hi) sep(hi)
//
// where lead is the comment run directly above a header (it sits at the end
// of the previous span), body runs from the header to the block's last line
// that is not separator or the next lead, and sep is the blank lines between.
// The result is
//
//	lead(hi) body(hi) sep(lo) lead(lo) body(lo) sep(hi)
func (f *File) swapAdjacent(lo int) []string {
	hi := lo + 1
	leadLo := f.leadStart(lo)
	sepLo, leadHi := f.tail(lo)
	sepHi, _ := f.tail(hi)
	end := f.spans[hi][1]
	if hi+1 < len(f.spans) {
		end = f.leadStart(hi + 1)
	}

	var unitHi, unitLo, mid, after []string
	unitHi = append(unitHi, f.lines[leadHi:f.spans[hi][0]]...)
	unitHi = append(unitHi, f.lines[f.spans[hi][0]:sepHi]...)
	unitLo = append(unitLo, f.lines[leadLo:f.spans[lo][0]]...)
	unitLo = append(unitLo, f.lines[f.spans[lo][0]:sepLo]...)
	mid = f.lines[sepLo:leadHi]
	after = f.lines[sepHi:end]

	out := make([]string, 0, len(f.lines))
	out = append(out, f.lines[:leadLo]...)
	for _, part := range [][]string{unitHi, mid, unitLo, after} {
		for _, l := range part {
			if n := len(out); n > 0 && lineEnd(out[n-1]) == "" {
				out[n-1] += f.eol // it was the file's last line; it is not now
			}
			out = append(out, l)
		}
	}
	out = append(out, f.lines[end:]...)

	// The file ends the way it did: without a newline if it had none.
	if n := len(out); n > 0 && len(f.lines) > 0 && lineEnd(f.lines[len(f.lines)-1]) == "" {
		out[n-1] = strings.TrimRight(out[n-1], "\r\n")
	}
	return out
}

// leadStart is where block k's lead begins: the first of the comment lines
// directly above its header, or the header itself if there are none.
//
// Only comments in the first column count: an indented comment is part of
// the block it is indented in. Comment lines at the very top of the file,
// with nothing before them, are the file's own header rather than the first
// host's label, and stay put.
func (f *File) leadStart(k int) int {
	h := f.spans[k][0]
	i := h
	// The previous span's first line is a header or the file's first line,
	// never part of a lead.
	for i-1 > f.spans[k-1][0] && isLabel(f.lines[i-1]) {
		i--
	}
	if k == 1 && i-1 == 0 && isLabel(f.lines[0]) {
		return h // the file's header, all the way to the first host
	}
	return i
}

// tail splits the end of block k: the body ends at sep, the blank lines run
// from sep to lead, and from lead on is the next block's lead (lead is the
// span's end when k is last).
func (f *File) tail(k int) (sep, lead int) {
	end := f.spans[k][1]
	lead = end
	if k+1 < len(f.spans) {
		lead = f.leadStart(k + 1)
	}
	sep = lead
	for sep > f.spans[k][0]+1 && strings.TrimSpace(f.lines[sep-1]) == "" {
		sep--
	}
	return sep, lead
}

// isLabel reports whether l is a comment in the first column.
func isLabel(l string) bool {
	return strings.HasPrefix(l, "#")
}
