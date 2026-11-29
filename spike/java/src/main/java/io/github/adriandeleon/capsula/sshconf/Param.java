package io.github.adriandeleon.capsula.sshconf;

import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

/** A single keyword/value line as written in the file. Unicode, not bytes. */
public record Param(String key, String value, String comment) {

    public Param(String key, String value) {
        this(key, value, "");
    }

    public Param withValue(String v) {
        return new Param(key, v, comment);
    }

    /**
     * Applies edited keyword values onto a block's existing parameters, touching
     * only managed keywords. A port of sshconf.MergeParams; see its doc comment
     * for the rules.
     */
    public static List<Param> merge(List<Param> original, Map<String, String> edited, List<String> managedOrder) {
        Set<String> managed = new LinkedHashSet<>();
        for (String k : managedOrder) managed.add(lower(k));
        Set<String> seen = new LinkedHashSet<>();
        List<Param> out = new ArrayList<>();
        for (Param p : original) {
            String lk = lower(p.key());
            if (!managed.contains(lk) || !seen.add(lk)) {
                out.add(p);
                continue;
            }
            String val = lookup(edited, lk);
            if (val == null) {
                out.add(p);
                continue;
            }
            if (val.isBlank()) continue;
            out.add(p.withValue(val));
        }
        for (String k : managedOrder) {
            String lk = lower(k);
            if (seen.contains(lk)) continue;
            String val = lookup(edited, lk);
            if (val == null || val.isBlank()) continue;
            out.add(new Param(k, val.strip()));
        }
        return out;
    }

    private static String lookup(Map<String, String> m, String lowerKey) {
        for (var e : m.entrySet()) if (lower(e.getKey()).equals(lowerKey)) return e.getValue();
        return null;
    }

    static String lower(String s) {
        return s.toLowerCase(Locale.ROOT);
    }
}
