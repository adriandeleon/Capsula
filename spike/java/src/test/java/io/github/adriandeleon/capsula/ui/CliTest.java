package io.github.adriandeleon.capsula.ui;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.io.PrintWriter;
import java.io.StringWriter;
import java.nio.file.Files;
import java.nio.file.Path;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import picocli.CommandLine;

/** Spike step 4: the picocli entry point, without starting the TUI. */
class CliTest {

    @TempDir
    Path tmp;

    record Run(int code, String out, String err) {}

    static Run run(String... args) {
        var out = new StringWriter();
        var err = new StringWriter();
        var cl = new CommandLine(new Main()).setOut(new PrintWriter(out)).setErr(new PrintWriter(err));
        int code = cl.execute(args);
        return new Run(code, out.toString(), err.toString());
    }

    @Test
    void listPrintsEveryHostBlockLikeTheUi() throws Exception {
        Path p = tmp.resolve("config");
        Files.writeString(p, """
                Host *
                  ServerAliveInterval 30
                Host prod-db
                  HostName db.prod.example.com
                Host bare
                """);
        Run r = run("--config", p.toString(), "list");
        assertEquals(0, r.code(), r.err());
        assertEquals("*\nprod-db\tdb.prod.example.com\nbare\n", r.out().replace(System.lineSeparator(), "\n"));
    }

    @Test
    void aMissingConfigListsNothing() {
        Run r = run("--config", tmp.resolve("nope").toString(), "list");
        assertEquals(0, r.code(), r.err());
        assertEquals("", r.out());
    }

    @Test
    void versionAndHelp() {
        assertTrue(run("--version").out().startsWith("capsula spike"));
        Run help = run("--help");
        assertEquals(0, help.code());
        assertTrue(help.out().contains("--config=FILE"), help.out());
        assertTrue(help.out().contains("list"), help.out());
    }

    @Test
    void aBadFlagIsAUsageError() {
        Run r = run("--nope");
        assertEquals(2, r.code());
        assertTrue(r.err().contains("Unknown option"), r.err());
    }
}
