package io.github.adriandeleon.capsula.ui;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import dev.tamboui.tui.event.KeyCode;
import dev.tamboui.tui.event.KeyEvent;
import io.github.adriandeleon.capsula.sshconf.ConfSet;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Deque;
import java.util.List;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

/** Spike step 3: the connect decision and the TUI/ssh loop, with no TTY and no ssh. */
class HandoffTest {

    static final String CONFIG = """
            Host *.internal
              User ops

            Host prod-db
              HostName db.prod.example.com
            """;

    @TempDir
    Path tmp;

    App load(Path explicit) throws Exception {
        Path p = tmp.resolve("config");
        Files.writeString(p, CONFIG);
        return new App(ConfSet.load(p), explicit);
    }

    static boolean key(App app, KeyCode code) {
        return app.update(KeyEvent.ofKey(code));
    }

    @Test
    void enterOnAHostStopsTheRunnerAndAsksForSsh() throws Exception {
        App app = load(null);
        app.update(KeyEvent.ofChar('j')); // past the pattern block
        assertFalse(key(app, KeyCode.ENTER), "the runner must stop so ssh can have the terminal");
        assertEquals(new App.Connect("prod-db", List.of("prod-db")), app.takeConnect());
        assertNull(app.takeConnect(), "a request is taken once");
    }

    @Test
    void anExplicitConfigIsPassedWithDashF() throws Exception {
        Path p = tmp.resolve("config");
        App app = load(p);
        app.update(KeyEvent.ofChar('j'));
        key(app, KeyCode.ENTER);
        assertEquals(List.of("-F", p.toString(), "prod-db"), app.takeConnect().args());
    }

    @Test
    void aPatternIsNotAHost() throws Exception {
        App app = load(null);
        assertTrue(key(app, KeyCode.ENTER));
        assertNull(app.takeConnect());
        assertTrue(app.status().contains("pattern"), app.status());
    }

    @Test
    void unsavedChangesBlockConnecting() throws Exception {
        App app = load(null);
        app.update(KeyEvent.ofChar('j'));
        app.update(KeyEvent.ofChar('e'));
        app.update(KeyEvent.ofChar('x')); // HostName gains an x
        while (app.mode() == App.Mode.FORM) key(app, KeyCode.ENTER);
        assertTrue(key(app, KeyCode.ENTER), "ssh would read the old file");
        assertNull(app.takeConnect());
        assertTrue(app.status().startsWith("unsaved changes"), app.status());
    }

    @Test
    void quittingIsNotConnecting() throws Exception {
        App app = load(null);
        app.update(KeyEvent.ofChar('j'));
        assertFalse(app.update(KeyEvent.ofChar('q')));
        assertNull(app.takeConnect());
    }

    /**
     * Two connects, then quit. Each TUI stretch is a fresh run over the same app,
     * so the selection and the status survive the handoff.
     */
    @Test
    void theLoopAlternatesTuiAndSshAndKeepsState() throws Exception {
        App app = load(null);
        Deque<List<String>> script = new ArrayDeque<>(List.of(
                List.of("j", "ENTER"), // select prod-db, connect
                List.of("ENTER"),      // still on prod-db: connect again
                List.of("q")));
        List<String> statusAtStart = new ArrayList<>();
        Main.Tui tui = a -> {
            statusAtStart.add(a.status());
            for (String k : script.pop()) {
                boolean go = k.equals("ENTER") ? key(a, KeyCode.ENTER) : a.update(KeyEvent.ofChar(k.charAt(0)));
                if (!go) return;
            }
        };
        List<List<String>> launched = new ArrayList<>();
        int[] exits = {0, 255};
        Main.Launcher launcher = argv -> {
            launched.add(argv);
            return exits[launched.size() - 1];
        };
        Main.loop(app, tui, launcher, "/opt/ssh");
        assertEquals(List.of(List.of("/opt/ssh", "prod-db"), List.of("/opt/ssh", "prod-db")), launched);
        assertEquals(List.of("", "ssh prod-db closed", "ssh prod-db exited: status 255"), statusAtStart);
        assertTrue(script.isEmpty());
    }

    @Test
    void sshThatCannotStartIsReportedAndTheUiComesBack() throws Exception {
        App app = load(null);
        Deque<List<String>> script = new ArrayDeque<>(List.of(List.of("j", "ENTER"), List.of("q")));
        Main.Tui tui = a -> {
            for (String k : script.pop()) {
                if (!(k.equals("ENTER") ? key(a, KeyCode.ENTER) : a.update(KeyEvent.ofChar(k.charAt(0))))) return;
            }
        };
        Main.loop(app, tui, argv -> { throw new IOException("no such file"); }, "nope");
        assertEquals("could not run ssh: no such file", app.status());
    }
}
