package io.github.adriandeleon.capsula.sshconf;

import java.util.Arrays;
import java.util.List;

/**
 * One physical line of a config file, lexed.
 *
 * <p>All strings here are <em>byte strings</em>: each char holds one byte
 * (ISO-8859-1), so a line round-trips exactly whatever its encoding. Go gets
 * this for free because its strings are bytes; a Java port that reads the file
 * as UTF-8 would silently replace malformed sequences and stop being
 * byte-exact. See {@link Text} for the boundary to real Unicode.
 *
 * <p>Unlike the Go version there is no separate parse tree: a block's lines are
 * lexed on demand from {@code ConfFile.lines}, so "nodes" and lines cannot
 * drift apart and {@code checkAlignment} has nothing to check.
 */
record Line(
        String raw, // the whole line, terminator included
        Type type,
        String indent,
        String key, // as written, case preserved; "" for blank/comment
        String value, // as written (quotes kept), trailing whitespace trimmed
        String comment // text after '#', without the '#'; "" if none
) {
    enum Type { BLANK, COMMENT, KV, HOST, MATCH, INCLUDE }

    boolean isHeader() {
        return type == Type.HOST || type == Type.MATCH;
    }

    /** Patterns of a Host line, or the condition words of a Match line. */
    List<String> words() {
        return value.isBlank() ? List.of() : Arrays.asList(value.trim().split("[ \t]+"));
    }

    static Line lex(String raw) {
        String body = raw;
        if (body.endsWith("\r\n")) body = body.substring(0, body.length() - 2);
        else if (body.endsWith("\n")) body = body.substring(0, body.length() - 1);

        int i = 0;
        while (i < body.length() && (body.charAt(i) == ' ' || body.charAt(i) == '\t')) i++;
        String indent = body.substring(0, i);
        String rest = body.substring(i);
        if (rest.isBlank()) return new Line(raw, Type.BLANK, indent, "", "", "");
        if (rest.charAt(0) == '#') return new Line(raw, Type.COMMENT, indent, "", "", rest.substring(1));

        // Keyword ends at whitespace or '='. The separator is whitespace with at
        // most one '=' in it, as in OpenSSH's strdelim().
        int k = 0;
        while (k < rest.length() && " \t=".indexOf(rest.charAt(k)) < 0) k++;
        String key = rest.substring(0, k);
        int v = k;
        while (v < rest.length() && (rest.charAt(v) == ' ' || rest.charAt(v) == '\t')) v++;
        if (v < rest.length() && rest.charAt(v) == '=') v++;
        while (v < rest.length() && (rest.charAt(v) == ' ' || rest.charAt(v) == '\t')) v++;

        String tail = rest.substring(v);
        int c = RAW_REST_OF_LINE.contains(key.toLowerCase(java.util.Locale.ROOT)) ? -1 : commentStart(tail);
        String value = (c < 0 ? tail : tail.substring(0, c)).stripTrailing();
        String comment = c < 0 ? "" : tail.substring(c + 1);

        Type type = switch (key.toLowerCase(java.util.Locale.ROOT)) {
            case "host" -> Type.HOST;
            case "match" -> Type.MATCH;
            case "include" -> Type.INCLUDE;
            default -> Type.KV;
        };
        return new Line(raw, type, indent, key, value, comment);
    }

    /**
     * Keywords whose value is the raw rest of the line, '#' and all (readconf.c
     * parse_command). Verified with ssh -G on OpenSSH 10.0:
     * {@code ProxyCommand nc %h %p # x} resolves to {@code nc %h %p # x}.
     */
    static final java.util.Set<String> RAW_REST_OF_LINE =
            java.util.Set.of("proxycommand", "localcommand", "remotecommand", "knownhostscommand");

    /**
     * Where a trailing comment starts, or -1.
     *
     * <p>OpenSSH's argv_split() ends the line at a '#' that begins a token: one
     * at the start of the value or after whitespace, outside double quotes. So
     * {@code foo#bar} is a value and {@code foo #bar} is a value plus a comment.
     * (kevinburke/ssh_config, which the Go version uses, treats any '#' as a
     * comment; the differential test reports where the two disagree.)
     */
    static int commentStart(String s) {
        boolean quoted = false;
        for (int i = 0; i < s.length(); i++) {
            char ch = s.charAt(i);
            if (ch == '"') quoted = !quoted;
            else if (ch == '#' && !quoted && (i == 0 || s.charAt(i - 1) == ' ' || s.charAt(i - 1) == '\t')) return i;
        }
        return -1;
    }
}
