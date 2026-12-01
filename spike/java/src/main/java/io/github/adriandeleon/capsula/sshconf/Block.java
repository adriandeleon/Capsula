package io.github.adriandeleon.capsula.sshconf;

import java.util.ArrayList;
import java.util.List;

/**
 * A view onto one block of a {@link ConfFile}. Like the Go version, a Block is
 * invalidated by any structural change to its file other than its own
 * {@link #update}; re-read {@link ConfSet#blocks()} after an add or delete.
 */
public final class Block {
    private final ConfFile file;
    private int index;
    private final Kind kind;
    private List<String> patterns;

    Block(ConfFile file, int index) {
        this.file = file;
        this.index = index;
        List<String> lines = file.blockLines(index);
        Line head = index == 0 || lines.isEmpty() ? null : Line.lex(lines.getFirst());
        if (head == null) {
            kind = Kind.GLOBAL;
            patterns = List.of();
        } else {
            kind = head.type() == Line.Type.MATCH ? Kind.MATCH : Kind.HOST;
            patterns = head.words().stream().map(Text::decode).toList();
        }
    }

    public ConfFile file() {
        return file;
    }

    public Kind kind() {
        return kind;
    }

    public List<String> patterns() {
        return patterns;
    }

    /** First non-negated pattern: what a user would type after "ssh". */
    public String alias() {
        for (String p : patterns) if (!p.startsWith("!")) return p;
        return patterns.isEmpty() ? "" : patterns.getFirst();
    }

    public String title() {
        return switch (kind) {
            case GLOBAL -> "(defaults)";
            case MATCH -> Text.decode(file.blockLines(index).getFirst()).strip();
            case HOST -> String.join(" ", patterns);
        };
    }

    private List<Line> body() {
        List<String> raw = file.blockLines(index);
        int skip = kind == Kind.GLOBAL ? 0 : 1;
        return raw.subList(Math.min(skip, raw.size()), raw.size()).stream().map(Line::lex).toList();
    }

    /** Keyword lines in file order, as written. Include is reported with key "Include". */
    public List<Param> params() {
        List<Param> out = new ArrayList<>();
        for (Line l : body()) {
            switch (l.type()) {
                case KV -> out.add(decoded(l));
                case INCLUDE -> out.add(new Param("Include", Text.decode(l.value()), Text.decode(l.comment())));
                default -> {}
            }
        }
        return out;
    }

    public String get(String key) {
        for (Param p : params()) if (p.key().equalsIgnoreCase(key)) return p.value();
        return "";
    }

    public List<String> identityFiles() {
        return params().stream().filter(p -> p.key().equalsIgnoreCase("IdentityFile")).map(Param::value).toList();
    }

    /**
     * Rewrites the block in place. Lines whose keyword, value and comment are
     * unchanged are emitted verbatim; only changed lines are re-rendered, with
     * the indentation of the line they replace.
     */
    public void update(List<String> newPatterns, List<Param> params) throws EditException {
        if (kind == Kind.MATCH) throw new EditException("block is read-only: Match blocks are conditional and are not rewritten");
        if (index < 0) throw new EditException("block must be reloaded before it can be edited");
        if (kind == Kind.HOST) Validate.patterns(newPatterns);
        Validate.params(params);

        String text = render(newPatterns, params);
        Validate.renderedBlock(text, kind, params);
        file.replaceBlock(index, ConfFile.splitLines(text));
        if (kind == Kind.HOST) patterns = List.copyOf(newPatterns);
    }

    public void delete() throws EditException {
        switch (kind) {
            case MATCH -> throw new EditException("block is read-only: Match blocks are conditional and are not removed");
            case GLOBAL -> throw new EditException("block is read-only: the defaults block is part of the file preamble");
            default -> {}
        }
        if (index < 0) throw new EditException("block must be reloaded before it can be deleted");
        file.removeBlock(index);
        index = -1;
    }

    private String render(List<String> newPatterns, List<Param> params) {
        List<String> raw = file.blockLines(index);
        String eol = file.eol;
        StringBuilder sb = new StringBuilder();
        int offset = 0;
        if (kind != Kind.GLOBAL) {
            offset = 1;
            if (patterns.equals(newPatterns) && !raw.isEmpty()) sb.append(raw.getFirst());
            else sb.append("Host ").append(Text.encode(String.join(" ", newPatterns))).append(eol);
        }

        boolean[] used = new boolean[params.size()];
        // Taken from the first keyword line; null until one is seen, because ""
        // is a real indent (preamble defaults are usually flush left).
        String indent = null;
        // New keywords go after the last keyword line, not at the very end of
        // the block, where they would follow the blank line and any comment
        // introducing the next Host. Same rule as the Go version.
        List<String> body = new ArrayList<>();
        int at = -1;
        for (int i = offset; i < raw.size(); i++) {
            String rawLine = raw.get(i);
            Line l = Line.lex(rawLine);
            if (l.type() == Line.Type.INCLUDE) {
                // Never rewritten. Like the Go version, it also consumes the
                // matching "Include" param, which params() reported and
                // MergeParams passes through; otherwise that param would be
                // appended below as a duplicate Include line.
                take(params, used, "Include");
                body.add(rawLine);
                at = body.size();
                continue;
            }
            if (l.type() != Line.Type.KV) {
                body.add(rawLine); // blank or comment
                continue;
            }
            at = body.size(); // after this line, or where it was if removed
            if (indent == null) indent = l.indent();
            int j = take(params, used, Text.decode(l.key()));
            if (j < 0) continue; // keyword removed
            Param p = params.get(j);
            // Compare in decoded (Unicode) form, never by re-encoding: a line
            // holding malformed UTF-8 decodes to U+FFFD, and re-encoding that
            // would make an untouched line look changed and rewrite it lossily.
            if (p.equals(decoded(l))) {
                body.add(rawLine);
            } else {
                String end = ConfFile.lineEnd(rawLine);
                body.add(paramLine(l.indent(), p, end.isEmpty() ? eol : end));
            }
            at = body.size();
        }
        if (at < 0) {
            // No keyword lines: straight after a Host header; in the preamble,
            // after its last non-blank line.
            at = 0;
            if (kind == Kind.GLOBAL) {
                for (int k = body.size(); k > 0; k--) {
                    if (!body.get(k - 1).isBlank()) {
                        at = k;
                        break;
                    }
                }
            }
        }
        // A Host block with no keywords yet follows the file's house style; the
        // preamble stays flush left. Same rule as the Go version.
        if (indent == null) indent = kind == Kind.GLOBAL ? "" : file.inferIndent();
        for (String line : body.subList(0, at)) emit(sb, line, eol);
        for (int j = 0; j < params.size(); j++) if (!used[j]) emit(sb, paramLine(indent, params.get(j), eol), eol);
        for (String line : body.subList(at, body.size())) emit(sb, line, eol);

        String out = sb.toString();
        if (!out.isEmpty() && !out.endsWith("\n")) out += eol;
        return out;
    }

    /**
     * Appends a line, first terminating the previous one if it had no newline.
     * Without this, a keyword added to the last block of a file that does not
     * end in a newline is welded onto the last line, and ssh then rejects the
     * whole file. The Go version had the same bug in Block.render.
     */
    private static void emit(StringBuilder sb, String line, String eol) {
        if (!sb.isEmpty() && sb.charAt(sb.length() - 1) != '\n') sb.append(eol);
        sb.append(line);
    }

    static Param decoded(Line l) {
        return new Param(Text.decode(l.key()), Text.decode(l.value()), Text.decode(l.comment()));
    }

    private static int take(List<Param> params, boolean[] used, String key) {
        for (int j = 0; j < params.size(); j++) {
            if (!used[j] && params.get(j).key().equalsIgnoreCase(key)) {
                used[j] = true;
                return j;
            }
        }
        return -1;
    }

    static String paramLine(String indent, Param p, String eol) {
        StringBuilder sb = new StringBuilder(indent).append(Text.encode(p.key()));
        if (!p.value().isEmpty()) sb.append(' ').append(Text.encode(p.value()));
        if (!p.comment().isEmpty()) sb.append(" #").append(Text.encode(p.comment()));
        return sb.append(eol).toString();
    }

    @Override
    public String toString() {
        return kind + " " + patterns;
    }
}
