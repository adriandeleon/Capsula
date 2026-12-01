package io.github.adriandeleon.capsula.ui;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import dev.tamboui.buffer.Buffer;
import dev.tamboui.layout.Rect;
import dev.tamboui.terminal.Frame;
import dev.tamboui.text.CharWidth;
import dev.tamboui.tui.event.KeyCode;
import dev.tamboui.tui.event.KeyEvent;
import dev.tamboui.tui.event.KeyModifiers;
import dev.tamboui.tui.event.ResizeEvent;
import io.github.adriandeleon.capsula.sshconf.ConfSet;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

/** Spike step 2: the TUI driven with synthetic events and rendered off-screen. No TTY. */
class AppTest {

    static final String CONFIG = """
            # mine
            Host prod-db
              HostName db.prod.example.com
              User dba
              ControlMaster auto # keep this

            Host prod-web
              HostName web.prod.example.com
              User deploy

            Host staging
              HostName 10.0.0.5
              User ops
            """;

    @TempDir
    Path tmp;

    App load(String text) throws Exception {
        Path p = tmp.resolve("config");
        Files.writeString(p, text);
        return new App(ConfSet.load(p));
    }

    String fileText() throws Exception {
        return Files.readString(tmp.resolve("config"));
    }

    static void type(App app, String s) {
        s.codePoints().forEach(c -> app.update(KeyEvent.ofChar(c)));
    }

    static void press(App app, KeyCode code) {
        app.update(KeyEvent.ofKey(code));
    }

    /** Enter moves to the next field; on the last field it submits. */
    static void submit(App app) {
        while (app.mode() == App.Mode.FORM && !app.form().onLastField()) press(app, KeyCode.ENTER);
        press(app, KeyCode.ENTER);
    }

    /** Renders into an off-screen buffer and returns its rows as text. */
    static List<String> screen(App app, int w, int h) {
        Buffer buf = Buffer.empty(new Rect(0, 0, w, h));
        app.render(Frame.forTesting(buf));
        List<String> rows = new ArrayList<>();
        for (int y = 0; y < h; y++) {
            var sb = new StringBuilder();
            for (int x = 0; x < w; x++) sb.append(buf.get(x, y).symbol());
            rows.add(sb.toString());
        }
        return rows;
    }

    @Test
    void filterNarrowsByAliasHostnameOrUserAndEscapeRestores() throws Exception {
        App app = load(CONFIG);
        assertEquals(List.of("prod-db", "prod-web", "staging"), app.visibleAliases());
        type(app, "/pdb"); // a subsequence: p-r-o-d-w-e-b matches too
        assertEquals(App.Mode.FILTER, app.mode());
        assertEquals(List.of("prod-db", "prod-web"), app.visibleAliases());
        press(app, KeyCode.ESCAPE);
        type(app, "/-db");
        assertEquals(List.of("prod-db"), app.visibleAliases());
        press(app, KeyCode.ESCAPE);
        assertEquals(List.of("prod-db", "prod-web", "staging"), app.visibleAliases());

        type(app, "/10.0"); // hostname
        assertEquals(List.of("staging"), app.visibleAliases());
        press(app, KeyCode.ENTER); // keep the filter, back to the list
        assertEquals(App.Mode.LIST, app.mode());
        assertEquals(List.of("staging"), app.visibleAliases());
        press(app, KeyCode.ESCAPE);
        type(app, "/deploy"); // user
        assertEquals(List.of("prod-web"), app.visibleAliases());
    }

    @Test
    void portFieldTakesDigitsOnlyAndBadValuesKeepTheFileUntouched() throws Exception {
        App app = load(CONFIG);
        String before = fileText();
        type(app, "e");
        assertEquals(App.Mode.FORM, app.mode());
        press(app, KeyCode.TAB);
        press(app, KeyCode.TAB);
        assertEquals("Port", app.form().focused());
        type(app, "7a0b000"); // letters are swallowed, not inserted
        assertEquals("70000", app.form().values().get("Port"));
        submit(app);
        assertEquals(App.Mode.FORM, app.mode(), "invalid input must keep the form open");
        assertEquals("1 to 65535", app.form().errors().get("Port"));
        assertEquals("Port", app.form().focused(), "focus jumps to the first bad field");
        assertEquals(before, fileText());
        assertTrue(String.join("\n", screen(app, 80, 24)).contains("Port: 1 to 65535"));
    }

    @Test
    void shiftTabMovesBack() throws Exception {
        App app = load(CONFIG);
        type(app, "e");
        press(app, KeyCode.TAB);
        app.update(KeyEvent.ofKey(KeyCode.TAB, KeyModifiers.of(false, false, true)));
        assertEquals("HostName", app.form().focused());
    }

    @Test
    void editKeepsUnmanagedKeywordsAndComments() throws Exception {
        App app = load(CONFIG);
        type(app, "e");
        // Clear HostName and type a new one.
        for (int i = 0; i < 40; i++) press(app, KeyCode.BACKSPACE);
        type(app, "db2.prod.example.com");
        press(app, KeyCode.TAB);
        press(app, KeyCode.TAB);
        type(app, "2222");
        submit(app);
        assertEquals(App.Mode.LIST, app.mode(), app.status());
        assertEquals("edited prod-db (unsaved; s to save)", app.status());
        type(app, "s");
        assertEquals("""
                # mine
                Host prod-db
                  HostName db2.prod.example.com
                  User dba
                  ControlMaster auto # keep this
                  Port 2222

                Host prod-web
                  HostName web.prod.example.com
                  User deploy

                Host staging
                  HostName 10.0.0.5
                  User ops
                """, fileText());
    }

    @Test
    void anEditSshWouldReadDifferentlyIsRefusedAndTheFormStaysOpen() throws Exception {
        App app = load(CONFIG);
        type(app, "e");
        for (int i = 0; i < 3; i++) press(app, KeyCode.TAB);
        assertEquals("IdentityFile", app.form().focused());
        type(app, "~/.ssh/key #2"); // ssh would read "~/.ssh/key" and a comment
        submit(app);
        assertEquals(App.Mode.FORM, app.mode());
        assertTrue(app.status().contains("read"), app.status());
        assertFalse(fileText().contains("IdentityFile"));
    }

    @Test
    void resizeJustRedraws() throws Exception {
        App app = load(CONFIG);
        assertTrue(app.update(ResizeEvent.of(10, 5)));
        assertDoesNotThrow(() -> screen(app, 10, 5));
    }

    /**
     * The Go version's TestFrameNeverExceedsTerminalWidth guards against widgets
     * that render wider than asked. TamboUI renders into a fixed-size buffer, so a
     * frame cannot be wider than the terminal; what is left to check is that every
     * mode renders at awkward sizes without throwing, that no row's display width
     * exceeds the terminal, and that the footer is cut rather than wrapped.
     */
    @Test
    void everyModeRendersAtAwkwardSizes() throws Exception {
        String wide = CONFIG + "\nHost 東京-db 🦀-box\n  HostName tokyo.example.com\n";
        List<App> apps = new ArrayList<>();
        apps.add(load(wide)); // list
        App filtering = load(wide);
        type(filtering, "/東");
        apps.add(filtering);
        App form = load(wide);
        type(form, "e");
        press(form, KeyCode.TAB);
        press(form, KeyCode.TAB);
        type(form, "99999");
        submit(form); // form with errors
        apps.add(form);
        apps.add(load("")); // no hosts at all

        int[] widths = {0, 1, 2, 3, 5, 9, 10, 19, 20, 21, 39, 40, 79, 80, 200};
        int[] heights = {0, 1, 2, 3, 4, 5, 10, 24};
        for (App app : apps) {
            for (int w : widths) {
                for (int h : heights) {
                    List<String> rows = assertDoesNotThrow(() -> screen(app, w, h), app.mode() + " at " + w + "x" + h);
                    for (String row : rows) {
                        assertTrue(CharWidth.of(row) <= w, app.mode() + " at " + w + "x" + h + ": " + row);
                    }
                }
            }
        }

        List<String> rows = screen(apps.get(0), 30, 10);
        String footer = rows.get(9);
        assertTrue(footer.startsWith("j/k move"), footer);
        assertTrue(footer.strip().endsWith("..."), "footer is cut with an ellipsis, not wrapped: " + footer);
        assertTrue(String.join("\n", screen(apps.get(1), 80, 24)).contains("東京-db"));
    }
}
