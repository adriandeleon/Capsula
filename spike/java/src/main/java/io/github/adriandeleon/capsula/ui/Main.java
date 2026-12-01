package io.github.adriandeleon.capsula.ui;

import dev.tamboui.tui.TuiRunner;
import io.github.adriandeleon.capsula.sshconf.ConfSet;
import java.io.IOException;
import java.io.PrintWriter;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.Callable;
import picocli.CommandLine;
import picocli.CommandLine.Command;
import picocli.CommandLine.Model.CommandSpec;
import picocli.CommandLine.Option;
import picocli.CommandLine.ParentCommand;
import picocli.CommandLine.Spec;

/**
 * The capsula command (step 4: picocli). With no subcommand it runs the TUI;
 * {@code list} prints the hosts, which needs no terminal and so smoke-tests a
 * native binary in CI. Flags follow Go's ({@code -config}, {@code -ssh},
 * {@code -version}) in picocli's double-dash form. The default config is
 * ~/.ssh/config; nothing is written until you press s.
 *
 * <p>Step 3, the ssh handoff. TuiRunner has no suspend/resume, and its input
 * thread reads the terminal for as long as the runner lives, so ssh cannot
 * share the terminal with a running runner. Instead, Enter makes the app quit
 * its runner; closing the runner restores the terminal exactly (termios, alt
 * screen, cursor, the SIGWINCH handler). ssh then runs with the inherited
 * terminal, and a new runner starts over the same {@link App}, which reads the
 * terminal's size afresh, so a resize while ssh ran is picked up.
 */
@Command(
        name = "capsula",
        version = "capsula spike (Java, step 4)",
        mixinStandardHelpOptions = true,
        description = "Terminal UI for managing ~/.ssh/config (Java spike).",
        subcommands = Main.ListHosts.class)
public final class Main implements Callable<Integer> {

    @Option(names = "--config", paramLabel = "FILE", description = "ssh config file (default: ~/.ssh/config)")
    Path config;

    @Option(names = "--ssh", paramLabel = "BIN", defaultValue = "ssh", description = "ssh binary (default: ${DEFAULT-VALUE})")
    String sshBin;

    Path configPath() {
        return config != null ? config : Path.of(System.getProperty("user.home"), ".ssh", "config");
    }

    /** One stretch of TUI, from taking the terminal to giving it back. */
    interface Tui {
        void run(App app) throws Exception;
    }

    /** Runs a command attached to the terminal and returns its exit status. */
    interface Launcher {
        int run(List<String> argv) throws IOException, InterruptedException;
    }

    public static void main(String[] args) {
        System.exit(new CommandLine(new Main()).execute(args));
    }

    @Override
    public Integer call() throws Exception {
        App app = new App(ConfSet.load(configPath()), config);
        loop(app, Main::runTui, Main::runAttached, sshBin);
        return 0;
    }

    /** Prints one host per line: alias, then HostName if set, tab-separated. */
    @Command(name = "list", mixinStandardHelpOptions = true, description = "Print the hosts, one per line.")
    static final class ListHosts implements Callable<Integer> {
        @ParentCommand
        Main parent;

        @Spec
        CommandSpec spec;

        @Override
        public Integer call() throws Exception {
            PrintWriter out = spec.commandLine().getOut();
            for (var b : ConfSet.load(parent.configPath()).hosts()) {
                String host = b.get("HostName");
                out.println(host.isEmpty() ? b.alias() : b.alias() + "\t" + host);
            }
            out.flush();
            return 0;
        }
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
