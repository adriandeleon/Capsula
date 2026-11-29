package io.github.adriandeleon.capsula.spike;

import io.github.adriandeleon.capsula.sshconf.Block;
import io.github.adriandeleon.capsula.sshconf.ConfFile;
import io.github.adriandeleon.capsula.sshconf.ConfSet;
import io.github.adriandeleon.capsula.sshconf.EditException;
import io.github.adriandeleon.capsula.sshconf.Kind;
import io.github.adriandeleon.capsula.sshconf.Param;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * Java side of the differential test: same input, script language and JSON
 * shape as spike/godump. See that file for the script syntax.
 */
public final class DiffDump {
    private static final List<String> MANAGED = List.of("HostName", "User", "Port", "IdentityFile", "ProxyJump");

    public static void main(String[] args) throws IOException {
        Path root = Path.of(args[0]);
        Path base = root.toAbsolutePath().getParent();
        Map<String, Object> o = new LinkedHashMap<>();
        ConfSet set = ConfSet.load(root);
        o.put("loadError", false);
        o.put("before", dump(set, base));
        List<String> ops = new ArrayList<>();
        if (args.length > 1) {
            for (String line : Files.readAllLines(Path.of(args[1]))) {
                line = line.strip();
                if (line.isEmpty() || line.startsWith("#")) continue;
                ops.add(apply(set, line.split("[ \t]+")) ? "ok" : "err");
            }
        }
        o.put("ops", ops);
        o.put("after", dump(set, base));
        List<Object> files = new ArrayList<>();
        for (ConfFile f : set.files()) {
            Map<String, Object> m = new LinkedHashMap<>();
            m.put("name", rel(base, f.path()));
            m.put("editable", f.editable());
            m.put("bytes", new String(f.bytes(), StandardCharsets.UTF_8));
            files.add(m);
        }
        o.put("files", files);
        if (!set.files().isEmpty()) {
            Path tmp = Files.createTempFile("javadump-", "");
            try {
                Files.write(tmp, set.files().getFirst().bytes());
                ConfSet again = ConfSet.load(tmp);
                List<Object> parsed = new ArrayList<>();
                for (Block b : again.blocks()) {
                    if (b.file() != again.files().getFirst()) continue;
                    parsed.add(block(b, rel(base, set.files().getFirst().path())));
                }
                o.put("finalParsed", parsed);
            } finally {
                Files.deleteIfExists(tmp);
            }
        } else {
            o.put("finalParsed", null);
        }
        System.out.println(Json.write(o));
    }

    private static String rel(Path base, Path p) {
        return base.relativize(p.toAbsolutePath().normalize()).toString();
    }

    private static List<Object> dump(ConfSet set, Path base) {
        List<Object> out = new ArrayList<>();
        for (Block b : set.blocks()) out.add(block(b, rel(base, b.file().path())));
        return out;
    }

    private static Map<String, Object> block(Block b, String file) {
        Map<String, Object> m = new LinkedHashMap<>();
        m.put("file", file);
        m.put("kind", b.kind().toString());
        m.put("patterns", b.patterns());
        List<Object> ps = new ArrayList<>();
        for (Param p : b.params()) {
            Map<String, Object> pm = new LinkedHashMap<>();
            pm.put("key", p.key());
            pm.put("value", p.value());
            pm.put("comment", p.comment());
            ps.add(pm);
        }
        m.put("params", ps);
        return m;
    }

    private static Block find(ConfSet set, String alias) {
        for (Block b : set.blocks()) {
            if (alias.equals("@global") && b.kind() == Kind.GLOBAL && b.file() == set.files().getFirst()) return b;
            if (b.kind() == Kind.HOST && b.alias().equals(alias)) return b;
        }
        return null;
    }

    private static boolean apply(ConfSet set, String[] f) {
        try {
            String op = f[0];
            if (op.equals("add")) {
                if (set.files().isEmpty()) return false;
                List<Param> ps = new ArrayList<>();
                for (String a : Arrays.copyOfRange(f, 2, f.length)) ps.add(kv(a));
                set.addHost(set.files().getFirst(), List.of(f[1]), ps);
                return true;
            }
            Block b = find(set, f[1]);
            if (b == null) return false;
            switch (op) {
                case "set" -> {
                    List<Param> ps = new ArrayList<>(b.params());
                    String val = String.join(" ", Arrays.copyOfRange(f, 3, f.length));
                    boolean done = false;
                    for (int i = 0; i < ps.size(); i++) {
                        if (ps.get(i).key().equalsIgnoreCase(f[2])) {
                            ps.set(i, ps.get(i).withValue(val));
                            done = true;
                            break;
                        }
                    }
                    if (!done) ps.add(new Param(f[2], val));
                    b.update(b.patterns(), ps);
                }
                case "unset" -> {
                    List<Param> ps = new ArrayList<>(b.params());
                    for (int i = 0; i < ps.size(); i++) {
                        if (ps.get(i).key().equalsIgnoreCase(f[2])) {
                            ps.remove(i);
                            break;
                        }
                    }
                    b.update(b.patterns(), ps);
                }
                case "rename" -> b.update(List.of(Arrays.copyOfRange(f, 2, f.length)), b.params());
                case "merge" -> {
                    Map<String, String> m = new LinkedHashMap<>();
                    for (String a : Arrays.copyOfRange(f, 2, f.length)) {
                        Param p = kv(a);
                        m.put(p.key(), p.value());
                    }
                    b.update(b.patterns(), Param.merge(b.params(), m, MANAGED));
                }
                case "delete" -> b.delete();
                default -> {
                    return false;
                }
            }
            return true;
        } catch (EditException e) {
            System.err.println("op error: " + e.getMessage());
            return false;
        }
    }

    private static Param kv(String a) {
        int i = a.indexOf('=');
        return i < 0 ? new Param(a, "") : new Param(a.substring(0, i), a.substring(i + 1));
    }
}
