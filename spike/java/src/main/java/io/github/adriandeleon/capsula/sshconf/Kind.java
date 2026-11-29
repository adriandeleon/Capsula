package io.github.adriandeleon.capsula.sshconf;

import java.util.Locale;

/** The three sorts of block that can appear in a config file. */
public enum Kind {
    /** The implicit block before any Host or Match line. */
    GLOBAL,
    /** An ordinary {@code Host <patterns>} block. */
    HOST,
    /** A {@code Match ...} block. Conditional, so read-only. */
    MATCH;

    @Override
    public String toString() {
        return name().toLowerCase(Locale.ROOT);
    }
}
