package io.github.adriandeleon.capsula.ui;

import dev.tamboui.tui.TuiRunner;
import io.github.adriandeleon.capsula.sshconf.ConfSet;
import java.io.IOException;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;

/**
 * Runs the spike in a real terminal:
 * {@code java -cp target/classes:<deps> io.github.adriandeleon.capsula.ui.Main [--ssh BIN] [config]}.
 * The default is ~/.ssh/config; nothing is written until you press s.
 *
 * <p>Step 3, the ssh handoff. TuiRunner has no suspend/resume, and its input
 * thread reads the terminal for as long as the runner lives, so ssh cannot
 * share the terminal with a running runner. Instead, Enter makes the app quit
 * its runner; closing the runner restores the terminal exactly (termios, alt
 * screen, cursor, the SIGWINCH handler). ssh then runs with the inherited
 * terminal, and a new runner starts over the same {@link App}, which reads the
 * terminal's size afresh, so a resize while ssh ran is picked up.
 */
public final class Main {
    private Main() {}

    /** One stretch of TUI, from taking the terminal to giving it back. */
    interface Tui {
        void run(App app) throws Exception;
    }

    /** Runs a command attached to the terminal and returns its exit status. */
    interface Launcher {
        int run(List<String> argv) throws IOException, InterruptedException;
    }

    public static void main(String[] args) throws Exception {
        String sshBin = "ssh";
        Path config = null;
        for (int i = 0; i < args.length; i++) {
            if (args[i].equals("--ssh") && i + 1 < args.length) sshBin = args[++i];
            else config = Path.of(args[i]);
        }
        Path path = config != null ? config : Path.of(System.getProperty("user.home"), ".ssh", "config");
        App app = new App(ConfSet.load(path), config);
        loop(app, Main::runTui, Main::runAttached, sshBin);
    }

    /** Alternates TUI and ssh until the app quits without asking to connect. */
    static void loop(App app, Tui tui, Launcher launcher, String sshBin) throws Exception {
        while (true) {
            tui.run(app);
            App.Connect c = app.takeConnect();
            if (c == null) return;
            var argv = new ArrayList<String>();
            argv.add(sshBin);
            argv.addAll(c.args());
            try {
                app.connected(c.alias(), launcher.run(argv), null);
            } catch (IOException e) {
                app.connected(c.alias(), -1, e.getMessage());
            }
        }
    }

    static void runTui(App app) throws Exception {
        try (TuiRunner tui = TuiRunner.create()) {
            tui.run(app, app);
        }
    }

    /**
     * Runs argv with the terminal inherited. Ctrl-C before ssh has put the
     * terminal in raw mode (connecting, a password prompt) sends SIGINT to the
     * whole foreground process group, this JVM included; without a handler the
     * JVM would exit and take the UI with it. A no-op handler, not SIG_IGN, so
     * ssh does not inherit an ignored SIGINT across exec and can still be
     * interrupted.
     */
    static int runAttached(List<String> argv) throws IOException, InterruptedException {
        try (var _ = Interrupts.ignoreInThisProcess()) {
            Process p = new ProcessBuilder(argv).inheritIO().start();
            return p.waitFor();
        }
    }

    /**
     * sun.misc.Signal through reflection, as TamboUI's own SignalBridge does:
     * a direct reference is an unsuppressible "proprietary API" warning, which
     * -Werror turns into a build failure.
     */
    static final class Interrupts implements AutoCloseable {
        private final Object signal;
        private final Object previous;
        private final Method handle;

        private Interrupts(Object signal, Object previous, Method handle) {
            this.signal = signal;
            this.previous = previous;
            this.handle = handle;
        }

        static Interrupts ignoreInThisProcess() {
            try {
                Class<?> sig = Class.forName("sun.misc.Signal");
                Class<?> handler = Class.forName("sun.misc.SignalHandler");
                Object signal = sig.getConstructor(String.class).newInstance("INT");
                Object noop = Proxy.newProxyInstance(Main.class.getClassLoader(), new Class<?>[] {handler},
                        (proxy, method, a) -> switch (method.getName()) {
                            case "hashCode" -> System.identityHashCode(proxy);
                            case "equals" -> proxy == a[0];
                            case "toString" -> "capsula-ignore-SIGINT";
                            default -> null; // handle(Signal): do nothing
                        });
                Method handle = sig.getMethod("handle", sig, handler);
                return new Interrupts(signal, handle.invoke(null, signal, noop), handle);
            } catch (ReflectiveOperationException e) {
                throw new IllegalStateException("cannot install a SIGINT handler", e);
            }
        }

        @Override
        public void close() {
            try {
                handle.invoke(null, signal, previous);
            } catch (ReflectiveOperationException e) {
                throw new IllegalStateException("cannot restore the SIGINT handler", e);
            }
        }
    }
}
