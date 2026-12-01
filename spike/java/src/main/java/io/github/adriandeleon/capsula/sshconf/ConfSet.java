package io.github.adriandeleon.capsula.sshconf;

import java.io.IOException;
import java.nio.file.DirectoryStream;
import java.nio.file.FileSystems;
import java.nio.file.Files;
import java.nio.file.NoSuchFileException;
import java.nio.file.Path;
import java.nio.file.PathMatcher;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/** A loaded config together with every file reachable from it through Include. */
public final class ConfSet {
    /** OpenSSH's own limit on nested Include directives. */
    static final int MAX_INCLUDE_DEPTH = 5;

    private final List<ConfFile> files = new ArrayList<>();

    public List<ConfFile> files() {
        return files;
    }

    /** Loads path and its Includes. A missing root yields an empty set. */
    public static ConfSet load(Path path) throws IOException {
        ConfSet set = new ConfSet();
        set.load(path, 0, new HashSet<>());
        return set;
    }

    private void load(Path path, int depth, Set<Path> seen) throws IOException {
        if (depth > MAX_INCLUDE_DEPTH) return;
        if (!seen.add(path.toAbsolutePath().normalize())) return;
        byte[] raw;
        try {
            raw = Files.readAllBytes(path);
        } catch (NoSuchFileException e) {
            return; // no config yet, a dangling include, or a glob that matched nothing
        }
        ConfFile f = new ConfFile(path, ConfFile.splitLines(Text.fromBytes(raw)));
        files.add(f);
        Path dir = Path.of(System.getProperty("user.home"), ".ssh");
        for (String l : f.lines) {
            Line x = Line.lex(l);
            if (x.type() != Line.Type.INCLUDE) continue;
            for (String arg : x.words()) for (Path inc : expandInclude(Text.decode(arg), dir)) load(inc, depth + 1, seen);
        }
    }

    /**
     * Resolves one Include argument. As in OpenSSH, a relative path in a user
     * config is taken against ~/.ssh (sshDir), wherever the config lives: ssh
     * treats a file given with -F as a user config. Same rule as the Go version.
     */
    static List<Path> expandInclude(String arg, Path sshDir) throws IOException {
        arg = arg.replace("\"", ""); // words() splits on whitespace and keeps quotes
        if (arg.isEmpty()) return List.of();
        if (arg.equals("~") || arg.startsWith("~/")) arg = System.getProperty("user.home") + arg.substring(1);
        Path dir = sshDir;
        Path p = dir.resolve(arg);
        if (!Validate.containsAny(arg, "*?[")) return List.of(p);
        return glob(p);
    }

    /** filepath.Glob semantics: wildcards in any component, results sorted per directory. */
    private static List<Path> glob(Path pattern) throws IOException {
        List<Path> current = List.of(pattern.getRoot() == null ? Path.of("") : pattern.getRoot());
        for (Path part : pattern) {
            String comp = part.toString();
            List<Path> next = new ArrayList<>();
            for (Path base : current) {
                if (!Validate.containsAny(comp, "*?[")) {
                    Path c = base.resolve(comp);
                    if (Files.exists(c)) next.add(c);
                    continue;
                }
                if (!Files.isDirectory(base)) continue;
                PathMatcher m = FileSystems.getDefault().getPathMatcher("glob:" + comp);
                List<Path> hits = new ArrayList<>();
                try (DirectoryStream<Path> ds = Files.newDirectoryStream(base)) {
                    for (Path c : ds) if (m.matches(c.getFileName())) hits.add(c);
                }
                hits.sort(null);
                next.addAll(hits);
            }
            current = next;
        }
        return current;
    }

    /** The loaded file at path, or a new empty in-memory one. Nothing touches disk until save. */
    public ConfFile ensureFile(Path path) {
        for (ConfFile f : files) if (f.path().equals(path)) return f;
        ConfFile f = new ConfFile(path, List.of());
        files.add(f);
        return f;
    }

    /** Every block in every file, in file order. Order is meaning: never sort it. */
    public List<Block> blocks() {
        List<Block> out = new ArrayList<>();
        for (ConfFile f : files) {
            int n = f.spans().size();
            for (int i = 0; i < n; i++) out.add(new Block(f, i));
        }
        return out;
    }

    public List<Block> hosts() {
        return blocks().stream().filter(b -> b.kind() == Kind.HOST).toList();
    }

    public boolean dirty() {
        return files.stream().anyMatch(ConfFile::dirty);
    }

    public void save() throws IOException {
        for (ConfFile f : files) if (f.dirty()) f.save();
    }

    /** Appends a new Host block to f, in the file's own indentation style. */
    public Block addHost(ConfFile f, List<String> patterns, List<Param> params) throws EditException {
        if (f == null) throw new EditException("no target file");
        Validate.patterns(patterns);
        Validate.params(params);
        String indent = f.inferIndent();
        StringBuilder sb = new StringBuilder("Host ").append(Text.encode(String.join(" ", patterns))).append(f.eol);
        for (Param p : params) sb.append(Block.paramLine(indent, p, f.eol));
        String body = sb.toString();
        Validate.renderedBlock(body, Kind.HOST, params);

        List<String> lines = f.lines;
        if (!lines.isEmpty()) {
            int last = lines.size() - 1;
            // A file without a final newline would otherwise weld the new header onto its last line.
            if (ConfFile.lineEnd(lines.get(last)).isEmpty()) lines.set(last, lines.get(last) + f.eol);
            // Blank separator. It falls in the preceding block's span, as in ssh's own model.
            if (!lines.get(last).isBlank()) lines.add(f.eol);
        }
        lines.addAll(ConfFile.splitLines(body));
        f.dirty = true;
        return new Block(f, f.spans().size() - 1);
    }
}
