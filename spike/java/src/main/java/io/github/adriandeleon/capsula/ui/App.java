package io.github.adriandeleon.capsula.ui;

import dev.tamboui.layout.Constraint;
import dev.tamboui.layout.Layout;
import dev.tamboui.layout.Rect;
import dev.tamboui.style.Overflow;
import dev.tamboui.style.Style;
import dev.tamboui.terminal.Frame;
import dev.tamboui.text.Line;
import dev.tamboui.text.Span;
import dev.tamboui.text.Text;
import dev.tamboui.tui.EventHandler;
import dev.tamboui.tui.Renderer;
import dev.tamboui.tui.TuiRunner;
import dev.tamboui.tui.event.Event;
import dev.tamboui.tui.event.KeyCode;
import dev.tamboui.tui.event.KeyEvent;
import dev.tamboui.tui.event.TextEditing;
import dev.tamboui.widgets.block.Borders;
import dev.tamboui.widgets.input.TextInput;
import dev.tamboui.widgets.input.TextInputState;
import dev.tamboui.widgets.list.ListItem;
import dev.tamboui.widgets.list.ListState;
import dev.tamboui.widgets.list.ListWidget;
import dev.tamboui.widgets.paragraph.Paragraph;
import io.github.adriandeleon.capsula.sshconf.Block;
import io.github.adriandeleon.capsula.sshconf.ConfSet;
import io.github.adriandeleon.capsula.sshconf.EditException;
import io.github.adriandeleon.capsula.sshconf.Param;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.EnumSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * Spike step 2: the TUI skeleton on TamboUI. A filterable host list, a detail
 * pane, one validated edit form, a status line and a help footer.
 *
 * <p>Step 3: Enter asks to connect. The app cannot run ssh itself, because
 * TamboUI's input thread keeps reading the terminal; instead it records a
 * {@link Connect} and quits the runner, and {@link Main} runs ssh and then
 * starts a new runner over this same app (see {@link Main#loop}).
 *
 * <p>{@link #update(Event)} holds every decision and does no I/O except the
 * explicit save, so tests drive it with synthetic events and render into an
 * off-screen buffer, with no TTY. TamboUI's widget states are mutable objects,
 * so this is not the Go version's pure {@code Update(model, msg)}; it is one
 * mutable model behind one method, which tests just as well.
 */
public final class App implements EventHandler, Renderer {

    /** Keywords the form edits. Everything else in a block is kept as written (Param.merge). */
    static final List<String> MANAGED = List.of("HostName", "User", "Port", "IdentityFile", "ProxyJump");

    enum Mode { LIST, FILTER, FORM }

    /** A request to hand the terminal to ssh: the alias, and ssh's arguments. */
    record Connect(String alias, List<String> args) {}

    private final ConfSet set;
    /** The config given on the command line, or null for the default ~/.ssh/config. */
    private final Path explicitConfig;
    private Connect pending;
    private List<Block> visible = List.of();
    private final TextInputState filter = new TextInputState();
    private final ListState list = new ListState();
    private Mode mode = Mode.LIST;
    private Form form;
    private String status = "";
    private boolean statusIsError;

    public App(ConfSet set) {
        this(set, null);
    }

    /** @param explicitConfig the -F path to pass ssh, or null for the default config */
    public App(ConfSet set, Path explicitConfig) {
        this.set = set;
        this.explicitConfig = explicitConfig;
        refilter();
    }

    // ---- update ----

    @Override
    public boolean handle(Event event, TuiRunner runner) {
        if (!update(event)) runner.quit();
        return true;
    }

    /** Applies one event. Returns false when the app should quit. */
    boolean update(Event event) {
        if (!(event instanceof KeyEvent key) || !key.isPressOrRepeat()) return true; // resize: just redraw
        if (key.hasCtrl() && key.isCharIgnoreCase('c')) return false;
        return switch (mode) {
            case LIST -> updateList(key);
            case FILTER -> updateFilter(key);
            case FORM -> updateForm(key);
        };
    }

    private boolean updateList(KeyEvent key) {
        if (key.isChar('q')) return false;
        if (key.isKey(KeyCode.DOWN) || key.isChar('j')) list.selectNext(visible.size());
        else if (key.isKey(KeyCode.UP) || key.isChar('k')) list.selectPrevious();
        else if (key.isChar('/')) mode = Mode.FILTER;
        else if (key.isKey(KeyCode.ESCAPE)) { filter.clear(); refilter(); }
        else if (key.isChar('e')) openForm();
        else if (key.isChar('s')) save();
        else if (key.isKey(KeyCode.ENTER)) return !requestConnect();
        return true;
    }

    /**
     * Records a connect request, or explains why not. Returns true when the
     * runner should stop so the terminal can be handed over. Mirrors the Go
     * startConnect: patterns are not hosts, and unsaved edits are refused because
     * ssh reads the file on disk, not what the screen shows.
     */
    private boolean requestConnect() {
        var b = selected();
        if (b == null) return false;
        String alias = b.alias();
        if (alias.isEmpty() || alias.chars().anyMatch(c -> c == '*' || c == '?' || c == '!')) {
            setStatus("that is a pattern, not a host to connect to", true);
            return false;
        }
        if (set.dirty()) {
            setStatus("unsaved changes: press s to save, then Enter to connect", true);
            return false;
        }
        pending = new Connect(alias, sshArgs(alias));
        return true;
    }

    /** -F only for a non-default config, as in Go, so ssh's own search is unchanged. */
    List<String> sshArgs(String alias) {
        var args = new ArrayList<String>();
        if (explicitConfig != null) { args.add("-F"); args.add(explicitConfig.toString()); }
        args.add(alias);
        return List.copyOf(args);
    }

    /** Returns and clears the pending connect request, if any. */
    Connect takeConnect() {
        var c = pending;
        pending = null;
        return c;
    }

    /**
     * Reports how ssh ended. A non-zero exit is normal (the remote command
     * failed, the user was disconnected), so it is a plain status, not an error;
     * failing to start ssh at all is an error.
     */
    void connected(String alias, int exit, String startError) {
        if (startError != null) setStatus("could not run ssh: " + startError, true);
        else if (exit == 0) setStatus("ssh " + alias + " closed", false);
        else setStatus("ssh " + alias + " exited: status " + exit, false);
    }

    private boolean updateFilter(KeyEvent key) {
        if (key.isKey(KeyCode.ESCAPE)) { filter.clear(); mode = Mode.LIST; }
        else if (key.isKey(KeyCode.ENTER)) mode = Mode.LIST;
        else if (key.isKey(KeyCode.DOWN)) list.selectNext(visible.size());
        else if (key.isKey(KeyCode.UP)) list.selectPrevious();
        else TextEditing.handle(filter, key);
        refilter();
        return true;
    }

    private boolean updateForm(KeyEvent key) {
        if (key.isKey(KeyCode.ESCAPE)) { form = null; mode = Mode.LIST; setStatus("edit cancelled", false); return true; }
        boolean back = key.isKey(KeyCode.UP) || (key.isKey(KeyCode.TAB) && key.modifiers().shift());
        if (back) form.focusPrevious();
        else if (key.isKey(KeyCode.TAB) || key.isKey(KeyCode.DOWN)) form.focusNext();
        else if (key.isKey(KeyCode.ENTER)) {
            if (form.onLastField()) submit();
            else form.focusNext();
        } else form.type(key);
        return true;
    }

    private void openForm() {
        var b = selected();
        if (b == null) return;
        if (!b.file().editable()) { setStatus(b.file().path() + " is read-only", true); return; }
        form = Form.of(b);
        mode = Mode.FORM;
        status = "";
    }

    private void submit() {
        if (!form.validate()) { setStatus("fix the highlighted fields", true); return; }
        var b = form.block();
        try {
            b.update(b.patterns(), Param.merge(b.params(), form.values(), MANAGED));
        } catch (EditException e) {
            setStatus(e.getMessage(), true); // the form stays open with what was typed
            return;
        }
        String alias = b.alias();
        form = null;
        mode = Mode.LIST;
        refilter();
        selectAlias(alias);
        setStatus("edited " + alias + " (unsaved; s to save)", false);
    }

    private void save() {
        try {
            set.save();
            setStatus("saved", false);
        } catch (Exception e) {
            setStatus("save failed: " + e.getMessage(), true);
        }
    }

    private void refilter() {
        String q = filter.text();
        var keep = new ArrayList<Block>();
        for (var b : set.hosts()) {
            if (matches(q, b.alias()) || matches(q, b.get("HostName")) || matches(q, b.get("User"))) keep.add(b);
        }
        var before = selected();
        visible = List.copyOf(keep);
        if (visible.isEmpty()) list.select(null);
        else if (before != null && visible.contains(before)) list.select(visible.indexOf(before));
        else list.select(0);
    }

    /** Case-insensitive subsequence match: "pdb" matches "prod-db". */
    static boolean matches(String query, String s) {
        if (query.isEmpty()) return true;
        String q = query.toLowerCase(Locale.ROOT), t = s.toLowerCase(Locale.ROOT);
        int i = 0;
        for (int k = 0; k < t.length() && i < q.length(); k++) if (t.charAt(k) == q.charAt(i)) i++;
        return i == q.length();
    }

    private void selectAlias(String alias) {
        for (int i = 0; i < visible.size(); i++) if (visible.get(i).alias().equals(alias)) list.select(i);
    }

    private Block selected() {
        Integer i = list.selected();
        return i == null || i >= visible.size() ? null : visible.get(i);
    }

    private void setStatus(String s, boolean error) {
        status = s;
        statusIsError = error;
    }

    // ---- view ----

    @Override
    public void render(Frame frame) {
        Rect area = frame.area();
        List<Rect> rows = Layout.vertical()
                .constraints(Constraint.fill(), Constraint.length(1), Constraint.length(1))
                .split(area);
        List<Rect> cols = Layout.horizontal()
                .constraints(Constraint.percentage(40), Constraint.fill())
                .split(rows.get(0));
        renderList(frame, cols.get(0));
        if (mode == Mode.FORM) form.render(frame, cols.get(1));
        else renderDetail(frame, cols.get(1));
        line(frame, rows.get(1), status, statusIsError ? Style.create().bold().reversed() : Style.create());
        line(frame, rows.get(2), help(), Style.create().dim());
    }

    private void renderList(Frame frame, Rect area) {
        boolean showFilter = mode == Mode.FILTER || !filter.text().isEmpty();
        List<Rect> parts = Layout.vertical()
                .constraints(Constraint.length(showFilter ? 1 : 0), Constraint.fill())
                .split(area);
        if (showFilter) {
            var input = TextInput.builder().placeholder("filter").build();
            Rect r = parts.get(0);
            line(frame, new Rect(r.x(), r.y(), Math.min(2, r.width()), r.height()), "/ ", Style.create());
            Rect field = new Rect(r.x() + Math.min(2, r.width()), r.y(), Math.max(0, r.width() - 2), r.height());
            if (mode == Mode.FILTER) input.renderWithCursor(field, frame.buffer(), filter, frame);
            else input.render(field, frame.buffer(), filter);
        }
        var items = visible.stream().map(b -> ListItem.from(b.alias())).toArray(ListItem[]::new);
        var widget = ListWidget.builder()
                .items(items)
                .block(bordered("Hosts " + visible.size() + "/" + set.hosts().size()))
                .highlightStyle(Style.create().reversed())
                .highlightSymbol("> ")
                .build();
        frame.renderStatefulWidget(widget, parts.get(1), list);
    }

    private void renderDetail(Frame frame, Rect area) {
        var b = selected();
        var lines = new ArrayList<Line>();
        if (b == null) {
            lines.add(Line.from(set.hosts().isEmpty() ? "no hosts" : "no host matches the filter"));
        } else {
            for (Param p : b.params()) {
                var spans = new ArrayList<Span>();
                spans.add(Span.styled(p.key(), Style.create().bold()));
                spans.add(Span.raw(" " + p.value()));
                if (!p.comment().isEmpty()) spans.add(Span.styled("  #" + p.comment(), Style.create().dim()));
                lines.add(Line.from(spans));
            }
            if (!b.file().editable()) lines.add(Line.styled("read-only file", Style.create().dim()));
        }
        String title = b == null ? "" : b.title();
        frame.renderWidget(Paragraph.builder()
                .text(Text.from(lines))
                .overflow(Overflow.ELLIPSIS)
                .block(bordered(title))
                .build(), area);
    }

    private String help() {
        return switch (mode) {
            case LIST -> "j/k move  / filter  e edit  s save  enter connect  q quit";
            case FILTER -> "type to filter  enter keep  esc clear";
            case FORM -> "tab/shift-tab move  enter next/save  esc cancel";
        };
    }

    static dev.tamboui.widgets.block.Block bordered(String title) {
        return dev.tamboui.widgets.block.Block.builder().title(title).borders(EnumSet.allOf(Borders.class)).build();
    }

    /** One line of text, cut with an ellipsis rather than wrapped, whatever the width. */
    static void line(Frame frame, Rect area, String text, Style style) {
        frame.renderWidget(Paragraph.builder()
                .text(Text.from(Line.styled(text, style)))
                .overflow(Overflow.ELLIPSIS)
                .build(), area);
    }

    // ---- test access ----

    Mode mode() { return mode; }
    String status() { return status; }
    List<String> visibleAliases() { return visible.stream().map(Block::alias).toList(); }
    Form form() { return form; }

    /** The edit form: one text input per managed keyword, validated on submit. */
    static final class Form {
        private final Block block;
        private final Map<String, TextInputState> fields = new LinkedHashMap<>();
        private final Map<String, String> errors = new LinkedHashMap<>();
        private int focus;

        private Form(Block block) {
            this.block = block;
            for (String k : MANAGED) fields.put(k, new TextInputState(block.get(k)));
        }

        static Form of(Block b) {
            return new Form(b);
        }

        Block block() { return block; }
        boolean onLastField() { return focus == MANAGED.size() - 1; }
        void focusNext() { focus = Math.min(focus + 1, MANAGED.size() - 1); }
        void focusPrevious() { focus = Math.max(focus - 1, 0); }
        String focused() { return MANAGED.get(focus); }
        Map<String, String> errors() { return errors; }

        void type(KeyEvent key) {
            String k = focused();
            if (k.equals("Port")) TextEditing.handle(fields.get(k), key, Character::isDigit);
            else TextEditing.handle(fields.get(k), key);
            errors.remove(k);
        }

        Map<String, String> values() {
            var out = new LinkedHashMap<String, String>();
            fields.forEach((k, s) -> out.put(k, s.text().strip()));
            return out;
        }

        /** Field-level checks. Whether ssh reads the result back as typed is checked by Block.update. */
        boolean validate() {
            errors.clear();
            var v = values();
            if (v.get("HostName").isEmpty()) errors.put("HostName", "required");
            for (String k : MANAGED) {
                if (v.get(k).chars().anyMatch(Character::isWhitespace) && !k.equals("IdentityFile")) {
                    errors.put(k, "no spaces");
                }
            }
            String port = v.get("Port");
            if (!port.isEmpty()) {
                int n;
                try { n = Integer.parseInt(port); } catch (NumberFormatException e) { n = -1; }
                if (n < 1 || n > 65535) errors.put("Port", "1 to 65535");
            }
            if (!errors.isEmpty()) focus = MANAGED.indexOf(errors.keySet().iterator().next());
            return errors.isEmpty();
        }

        void render(Frame frame, Rect area) {
            var outer = bordered("Edit " + block.alias());
            frame.renderWidget(outer, area);
            Rect inner = outer.inner(area);
            var constraints = new ArrayList<Constraint>();
            for (int i = 0; i < MANAGED.size(); i++) constraints.add(Constraint.length(1));
            constraints.add(Constraint.fill());
            List<Rect> rows = Layout.vertical().constraints(constraints).split(inner);
            int labelWidth = 14;
            for (int i = 0; i < MANAGED.size(); i++) {
                String k = MANAGED.get(i);
                Rect r = rows.get(i);
                int lw = Math.min(labelWidth, r.width());
                String err = errors.get(k);
                Style label = err != null ? Style.create().bold().reversed() : i == focus ? Style.create().bold() : Style.create();
                line(frame, new Rect(r.x(), r.y(), lw, r.height()), k, label);
                Rect field = new Rect(r.x() + lw, r.y(), Math.max(0, r.width() - lw), r.height());
                var input = TextInput.builder().placeholder(err != null ? err : "").build();
                if (i == focus) input.renderWithCursor(field, frame.buffer(), fields.get(k), frame);
                else input.render(field, frame.buffer(), fields.get(k));
            }
            if (!errors.isEmpty()) {
                var msg = new StringBuilder();
                errors.forEach((k, e) -> msg.append(k).append(": ").append(e).append("  "));
                line(frame, rows.get(MANAGED.size()), msg.toString().strip(), Style.create().bold());
            }
        }
    }
}
