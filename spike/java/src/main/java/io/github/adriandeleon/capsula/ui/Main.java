package io.github.adriandeleon.capsula.ui;

import dev.tamboui.tui.TuiRunner;
import io.github.adriandeleon.capsula.sshconf.ConfSet;
import java.nio.file.Path;

/**
 * Runs the step-2 skeleton in a real terminal:
 * {@code java -cp target/classes:<deps> io.github.adriandeleon.capsula.ui.Main [config]}.
 * The default is ~/.ssh/config; nothing is written until you press s.
 */
public final class Main {
    private Main() {}

    public static void main(String[] args) throws Exception {
        Path config = args.length > 0 ? Path.of(args[0]) : Path.of(System.getProperty("user.home"), ".ssh", "config");
        App app = new App(ConfSet.load(config));
        try (TuiRunner tui = TuiRunner.create()) {
            tui.run(app, app);
        }
    }
}
