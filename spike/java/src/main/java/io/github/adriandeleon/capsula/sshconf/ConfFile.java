package io.github.adriandeleon.capsula.sshconf;

import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.channels.FileChannel;
import java.nio.file.FileAlreadyExistsException;
import java.nio.file.Files;
import java.nio.file.NoSuchFileException;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.nio.file.StandardOpenOption;
import java.nio.file.attribute.PosixFilePermission;
import java.nio.file.attribute.PosixFilePermissions;
import java.util.ArrayList;
import java.util.EnumSet;
import java.util.List;
import java.util.Set;

/**
 * One physical configuration file.
 *
 * <p>{@link #lines} is the single source of truth: block spans and block
 * contents are derived from it on demand. Edits replace line ranges in place,
 * so there is no second structure to keep in step. That removes the
 * failure mode behind TestRepeatedEditsOfTheSameBlock and checkAlignment in
 * the Go version.
 */
public final class ConfFile {
    public static final String BACKUP_SUFFIX = ".capsula.bak";

    private final Path path;
    final List<String> lines; // byte strings, terminators kept
    final String eol;
    boolean dirty;

    ConfFile(Path path, List<String> lines) {
        this.path = path;
        this.lines = new ArrayList<>(lines);
        this.eol = dominantLineEnd(lines);
    }

    public Path path() {
        return path;
    }

    public boolean dirty() {
        return dirty;
    }

    /**
     * Always true in this design: the lexer is the only parser, so it cannot
     * disagree with itself. Kept so the UI contract matches the Go version.
     */
    public boolean editable() {
        return true;
    }

    public byte[] bytes() {
        return Text.toBytes(String.join("", lines));
    }

    /** One half-open [start, end) line range per block; span 0 is the preamble. */
    List<int[]> spans() {
        List<int[]> spans = new ArrayList<>();
        int start = 0;
        for (int i = 0; i < lines.size(); i++) {
            if (Line.lex(lines.get(i)).isHeader()) {
                spans.add(new int[] {start, i});
                start = i;
            }
        }
        spans.add(new int[] {start, lines.size()});
        return spans;
    }

    List<String> blockLines(int i) {
        int[] sp = spans().get(i);
        return lines.subList(sp[0], sp[1]);
    }

    void replaceBlock(int i, List<String> newLines) {
        int[] sp = spans().get(i);
        lines.subList(sp[0], sp[1]).clear();
        lines.addAll(sp[0], newLines);
        dirty = true;
    }

    /** Removes block i, plus one blank separator line before it if present. */
    void removeBlock(int i) {
        int[] sp = spans().get(i);
        int start = sp[0];
        if (i > 0 && start > 0 && Line.lex(lines.get(start - 1)).type() == Line.Type.BLANK) start--;
        lines.subList(start, sp[1]).clear();
        dirty = true;
    }

    /** The file's own indentation style, so new lines match their neighbours. */
    String inferIndent() {
        for (String l : lines) {
            Line x = Line.lex(l);
            if (x.isHeader() || x.type() == Line.Type.BLANK) continue;
            if (!x.indent().isEmpty()) return x.indent();
        }
        return "  ";
    }

    /**
     * Atomic save: temp file in the same directory, fsync, rename, with the
     * previous contents kept at {@code <file>.capsula.bak}.
     */
    public void save() throws IOException {
        Path dir = path.toAbsolutePath().getParent();
        if (!Files.isDirectory(dir)) {
            // ssh refuses a group- or world-accessible ~/.ssh.
            Files.createDirectories(dir, PosixFilePermissions.asFileAttribute(perms(0700)));
        }

        int mode = 0600;
        try {
            mode = toMode(Files.getPosixFilePermissions(path)) & ~0022;
        } catch (NoSuchFileException e) {
            // new file
        }

        Path tmp = Files.createTempFile(dir, ".capsula-", ".tmp", PosixFilePermissions.asFileAttribute(perms(0600)));
        try {
            Files.setPosixFilePermissions(tmp, perms(mode));
            try (FileChannel ch = FileChannel.open(tmp, StandardOpenOption.WRITE, StandardOpenOption.TRUNCATE_EXISTING)) {
                ByteBuffer buf = ByteBuffer.wrap(bytes());
                while (buf.hasRemaining()) ch.write(buf);
                ch.force(true);
            }
            backup(mode);
            Files.move(tmp, path, StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING);
        } finally {
            Files.deleteIfExists(tmp); // no-op once the move has succeeded
        }
        dirty = false;
    }

    private void backup(int mode) throws IOException {
        byte[] prev;
        try {
            prev = Files.readAllBytes(path);
        } catch (NoSuchFileException e) {
            return;
        }
        Path bak = path.resolveSibling(path.getFileName() + BACKUP_SUFFIX);
        try {
            Files.createFile(bak, PosixFilePermissions.asFileAttribute(perms(mode)));
        } catch (FileAlreadyExistsException e) {
            // like os.WriteFile: an existing file keeps its permissions
        }
        Files.write(bak, prev, StandardOpenOption.TRUNCATE_EXISTING);
    }

    static Set<PosixFilePermission> perms(int mode) {
        Set<PosixFilePermission> s = EnumSet.noneOf(PosixFilePermission.class);
        PosixFilePermission[] order = {
            PosixFilePermission.OTHERS_EXECUTE, PosixFilePermission.OTHERS_WRITE, PosixFilePermission.OTHERS_READ,
            PosixFilePermission.GROUP_EXECUTE, PosixFilePermission.GROUP_WRITE, PosixFilePermission.GROUP_READ,
            PosixFilePermission.OWNER_EXECUTE, PosixFilePermission.OWNER_WRITE, PosixFilePermission.OWNER_READ,
        };
        for (int bit = 0; bit < 9; bit++) if ((mode & (1 << bit)) != 0) s.add(order[bit]);
        return s;
    }

    static int toMode(Set<PosixFilePermission> s) {
        int m = 0;
        for (int bit = 0; bit < 9; bit++) if (s.contains(perms(1 << bit).iterator().next())) m |= 1 << bit;
        return m;
    }

    static List<String> splitLines(String s) {
        List<String> out = new ArrayList<>();
        int start = 0;
        for (int i = 0; i < s.length(); i++) {
            if (s.charAt(i) == '\n') {
                out.add(s.substring(start, i + 1));
                start = i + 1;
            }
        }
        if (start < s.length()) out.add(s.substring(start));
        return out;
    }

    static String lineEnd(String s) {
        if (s.endsWith("\r\n")) return "\r\n";
        if (s.endsWith("\n")) return "\n";
        return "";
    }

    static String dominantLineEnd(List<String> lines) {
        long crlf = lines.stream().filter(l -> l.endsWith("\r\n")).count();
        return crlf > 0 && crlf * 2 >= lines.size() ? "\r\n" : "\n";
    }
}
