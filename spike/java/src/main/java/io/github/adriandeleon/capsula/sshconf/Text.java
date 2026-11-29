package io.github.adriandeleon.capsula.sshconf;

import java.nio.charset.StandardCharsets;

/**
 * The boundary between byte strings (how files are held internally) and real
 * Unicode (what the public API and the UI see).
 */
final class Text {
    private Text() {}

    static String fromBytes(byte[] b) {
        return new String(b, StandardCharsets.ISO_8859_1);
    }

    static byte[] toBytes(String byteString) {
        return byteString.getBytes(StandardCharsets.ISO_8859_1);
    }

    /** Byte string to Unicode. Malformed UTF-8 becomes U+FFFD, for display only. */
    static String decode(String byteString) {
        return new String(toBytes(byteString), StandardCharsets.UTF_8);
    }

    /** Unicode to byte string, as UTF-8. */
    static String encode(String unicode) {
        return fromBytes(unicode.getBytes(StandardCharsets.UTF_8));
    }
}
