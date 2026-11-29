package io.github.adriandeleon.capsula.sshconf;

import java.util.ArrayList;
import java.util.List;

final class Validate {
    private Validate() {}

    static void patterns(List<String> patterns) throws EditException {
        if (patterns == null || patterns.isEmpty()) throw new EditException("a Host block needs at least one pattern");
        for (String p : patterns) {
            if (p.isEmpty()) throw new EditException("empty host pattern");
            if (containsAny(p, " \t\r\n#")) throw new EditException("invalid host pattern \"" + p + "\"");
        }
    }

    /** Rejects anything that would let a value break out of its own line. */
    static void params(List<Param> params) throws EditException {
        for (Param p : params) {
            if (p.key().isBlank()) throw new EditException("empty keyword");
            if (containsAny(p.key(), " \t\r\n#=")) throw new EditException("invalid keyword \"" + p.key() + "\"");
            if (containsAny(p.value(), "\r\n")) throw new EditException("value for " + p.key() + " spans multiple lines");
            if (containsAny(p.comment(), "\r\n")) throw new EditException("comment for " + p.key() + " spans multiple lines");
        }
    }

    /**
     * Re-lexes rendered text as a check that it says what was meant, before it
     * is spliced into the user's file.
     *
     * <p>Stricter than the Go version, which only checks the block count: every
     * keyword line must lex back to exactly one of the requested params. That
     * catches a value such as {@code a #b}, which would be written and then
     * read back by ssh as the value {@code a} plus a comment.
     */
    static void renderedBlock(String text, Kind kind, List<Param> params) throws EditException {
        List<Line> lines = ConfFile.splitLines(text).stream().map(Line::lex).toList();
        if (lines.isEmpty()) throw new EditException("render produced an empty block");
        long headers = lines.stream().filter(Line::isHeader).count();
        if (kind == Kind.GLOBAL ? headers != 0 : headers != 1 || lines.getFirst().type() != Line.Type.HOST) {
            throw new EditException("render produced more than one block");
        }

        List<Param> want = new ArrayList<>();
        for (Param p : params) {
            if (p.key().equalsIgnoreCase("Include")) continue;
            want.add(p);
        }
        for (Line l : lines) {
            if (l.type() != Line.Type.KV) continue;
            if (!want.remove(Block.decoded(l))) {
                throw new EditException("rendered line would read back differently: " + Text.decode(l.raw()).strip());
            }
        }
        if (!want.isEmpty()) {
            throw new EditException("value would not read back as written: " + Text.decode(want.getFirst().key()));
        }
    }

    static boolean containsAny(String s, String chars) {
        for (int i = 0; i < s.length(); i++) if (chars.indexOf(s.charAt(i)) >= 0) return true;
        return false;
    }
}
