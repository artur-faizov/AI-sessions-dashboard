package arturfaizov.aisessions;

import com.google.gson.JsonArray;
import com.google.gson.JsonElement;
import com.google.gson.JsonObject;
import com.intellij.icons.AllIcons;
import com.intellij.ide.BrowserUtil;
import com.intellij.ide.util.PropertiesComponent;
import com.intellij.notification.Notification;
import com.intellij.notification.NotificationAction;
import com.intellij.notification.NotificationGroupManager;
import com.intellij.notification.NotificationType;
import com.intellij.openapi.Disposable;
import com.intellij.openapi.actionSystem.ActionManager;
import com.intellij.openapi.actionSystem.ActionPopupMenu;
import com.intellij.openapi.actionSystem.AnActionEvent;
import com.intellij.openapi.actionSystem.DefaultActionGroup;
import com.intellij.openapi.application.ApplicationManager;
import com.intellij.openapi.application.ModalityState;
import com.intellij.openapi.fileChooser.FileChooser;
import com.intellij.openapi.fileChooser.FileChooserDescriptorFactory;
import com.intellij.openapi.ide.CopyPasteManager;
import com.intellij.openapi.project.DumbAwareAction;
import com.intellij.openapi.project.Project;
import com.intellij.openapi.ui.Messages;
import com.intellij.openapi.ui.popup.JBPopupFactory;
import com.intellij.openapi.util.IconLoader;
import com.intellij.ui.JBColor;
import com.intellij.ui.OnePixelSplitter;
import com.intellij.ui.ScrollPaneFactory;
import com.intellij.ui.components.JBCheckBox;
import com.intellij.ui.components.JBLabel;
import com.intellij.ui.components.JBList;
import com.intellij.ui.components.JBTextArea;
import com.intellij.util.concurrency.AppExecutorUtil;
import com.intellij.ui.scale.JBUIScale;
import com.intellij.util.ui.JBUI;
import com.intellij.util.ui.UIUtil;
import org.jetbrains.annotations.NotNull;
import org.jetbrains.annotations.Nullable;

import javax.swing.BoxLayout;
import javax.swing.DefaultListModel;
import javax.swing.Icon;
import javax.swing.JComponent;
import javax.swing.JList;
import javax.swing.JPanel;
import javax.swing.JSlider;
import javax.swing.ListCellRenderer;
import javax.swing.ListSelectionModel;
import javax.swing.SwingUtilities;
import java.awt.BasicStroke;
import java.awt.BorderLayout;
import java.awt.Color;
import java.awt.Component;
import java.awt.Dimension;
import java.awt.Font;
import java.awt.FontMetrics;
import java.awt.Graphics;
import java.awt.Graphics2D;
import java.awt.Point;
import java.awt.Rectangle;
import java.awt.RenderingHints;
import java.awt.datatransfer.StringSelection;
import java.awt.event.MouseAdapter;
import java.awt.event.MouseEvent;
import java.time.LocalDate;
import java.time.ZoneId;
import java.time.format.DateTimeFormatter;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Comparator;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.TimeUnit;

/**
 * Compact native view, laid out like the Herdr "AI sessions" panel: a window slider
 * (5 min..24 h) over a 3-day activity timeline whose selected span can be dragged, the
 * sessions active in that span grouped by project (subagents nested, a red band per AI
 * call, context size on the right) and, for the selected row, its calls below. Data comes
 * from the bundled server's JSON API every few seconds; agents that ask a question, need a
 * permission or finish raise IDE notifications.
 */
final class SessionsPanel extends JPanel implements Disposable {
    private static final long REFRESH_SEC = 5;
    private static final String NOTIFY_KEY = "aisessions.notify";
    private static final String P = "aisessions.compact.";
    private static final long MIN = 60_000, DAY = 86_400_000, DAYS = 3, TL = DAYS * DAY;
    private static final int REC_MIN = 5, REC_MAX = 24 * 60;

    private static final Color EKG = new Color(0xe5, 0x48, 0x4d);
    private static final JBColor TINT_200 = new JBColor(0xfbf3c6, 0x3d3820);
    private static final JBColor TINT_300 = new JBColor(0xece2fb, 0x3a2d55);
    private static final JBColor SEL = new JBColor(0x1e3a8a, 0x6f8fe8);
    private static final JBColor HOVER = new JBColor(new Color(0x1e, 0x3a, 0x8a, 0x66), new Color(0x6f, 0x8f, 0xe8, 0x66));
    private static final JBColor WAIT = new JBColor(0xC77C02, 0xE0AF68);
    private static final JBColor ACCENT = new JBColor(0x3574F0, 0x548AF7);

    private final Project project;
    private Api api;
    private List<Api.Node> roots = List.of();
    private final Map<String, String> lastState = new HashMap<>();
    private boolean firstLoad = true;
    private boolean disposed;
    private ScheduledFuture<?> timer;
    private String error = "";

    // the span: window size in minutes; pinned to now, else ending at `to`
    private int win;
    private boolean pinned;
    private long to;
    private boolean only;
    private final Set<String> closedGroups = new HashSet<>();
    private final Set<String> collapsed = new HashSet<>();

    private final JSlider slider = new JSlider(0, 1000);
    private final JBLabel winLabel = new JBLabel();
    private final JBCheckBox onlyBox = new JBCheckBox("Only this project");
    private final Timeline timeline = new Timeline();
    private final JBLabel spanLabel = new JBLabel();

    private final DefaultListModel<Row> rows = new DefaultListModel<>();
    private final JBList<Row> list = new JBList<>(rows);
    private final DefaultListModel<CallRow> callRows = new DefaultListModel<>();
    private final JBList<CallRow> callList = new JBList<>(callRows);
    private final JBLabel callsHeader = new JBLabel();
    private final JPanel callsPane = new JPanel(new BorderLayout());
    private final OnePixelSplitter split = new OnePixelSplitter(true, "aisessions.compact.split", 0.55f);
    private int hover = -1, callHover = -1;

    // selection: the row's key and node; the picked call per selected key
    private String selKey;
    private Api.Node selNode;
    private final Map<String, String> callPick = new HashMap<>();

    SessionsPanel(Project project) {
        super(new BorderLayout());
        this.project = project;
        PropertiesComponent pc = PropertiesComponent.getInstance(project);
        win = Math.max(REC_MIN, Math.min(REC_MAX, pc.getInt(P + "win", 15)));
        pinned = pc.getBoolean(P + "pinned", true);
        to = parseLong(pc.getValue(P + "to"), System.currentTimeMillis());
        only = pc.getBoolean(P + "only", true);
        String closed = pc.getValue(P + "closed", "");
        if (!closed.isEmpty()) closedGroups.addAll(Arrays.asList(closed.split("\n")));

        slider.setValue(recSliderPos(win));
        slider.addChangeListener(e -> {
            win = recWinAt(slider.getValue());
            clamp();
            if (!slider.getValueIsAdjusting()) save();
            rebuild();
        });
        winLabel.setFont(winLabel.getFont().deriveFont(Font.BOLD));
        onlyBox.setSelected(only);
        onlyBox.addActionListener(e -> {
            only = onlyBox.isSelected();
            save();
            rebuild();
        });
        spanLabel.setFont(JBUI.Fonts.smallFont());
        spanLabel.setForeground(UIUtil.getContextHelpForeground());

        JPanel winRow = new JPanel(new BorderLayout(JBUI.scale(6), 0));
        winRow.add(small(new JBLabel("Window")), BorderLayout.WEST);
        winRow.add(slider, BorderLayout.CENTER);
        winLabel.setPreferredSize(new Dimension(JBUI.scale(44), winLabel.getPreferredSize().height));
        winLabel.setHorizontalAlignment(JBLabel.RIGHT);
        winRow.add(winLabel, BorderLayout.EAST);
        JPanel onlyRow = new JPanel(new BorderLayout());
        onlyBox.setFont(JBUI.Fonts.smallFont());
        onlyRow.add(onlyBox, BorderLayout.WEST);
        JPanel buttons = new JPanel(new java.awt.FlowLayout(java.awt.FlowLayout.RIGHT, JBUI.scale(4), 0));
        buttons.add(button("Full view", "Open the full dashboard inside the IDE", () -> {
            if (fullView != null) fullView.run();
        }));
        buttons.add(button("Browser ↗", "Open the dashboard (the selected session) in the system browser", () -> {
            String u = sessionUrl();
            if (u != null) BrowserUtil.browse(u);
        }));
        onlyRow.add(buttons, BorderLayout.EAST);
        JPanel controls = new JPanel();
        controls.setLayout(new BoxLayout(controls, BoxLayout.Y_AXIS));
        for (JComponent c : new JComponent[]{onlyRow, winRow, timeline, spanLabel}) {
            c.setAlignmentX(LEFT_ALIGNMENT);
            controls.add(c);
        }
        controls.setBorder(JBUI.Borders.empty(4, 8, 4, 8));

        list.setCellRenderer(new RowView());
        list.setSelectionMode(ListSelectionModel.SINGLE_SELECTION);
        list.setFocusable(false);
        list.getEmptyText().setText("No sessions in this span");
        list.setBorder(JBUI.Borders.empty(0, 4));
        MouseAdapter rowMouse = new MouseAdapter() {
            @Override
            public void mousePressed(MouseEvent e) {
                int i = list.locationToIndex(e.getPoint());
                if (i < 0 || !list.getCellBounds(i, i).contains(e.getPoint())) return;
                Row r = rows.get(i);
                if (SwingUtilities.isRightMouseButton(e) || e.isPopupTrigger()) {
                    if (r.node != null) popup(r, e);
                    return;
                }
                if (!SwingUtilities.isLeftMouseButton(e)) return;
                int x = e.getX() - list.getCellBounds(i, i).x;
                if (r.node == null) {
                    if (!closedGroups.remove(r.key)) closedGroups.add(r.key);
                    save();
                } else if (r.kids && x >= r.chevX && x < r.chevX + JBUI.scale(14)) {
                    if (!collapsed.remove(r.node.id)) collapsed.add(r.node.id);
                } else {
                    select(r.key.equals(selKey) ? null : r);
                }
                rebuild();
            }

            @Override
            public void mouseMoved(MouseEvent e) {
                int i = list.locationToIndex(e.getPoint());
                if (i >= 0 && !list.getCellBounds(i, i).contains(e.getPoint())) i = -1;
                if (i != hover) {
                    hover = i;
                    list.repaint();
                }
            }

            @Override
            public void mouseExited(MouseEvent e) {
                hover = -1;
                list.repaint();
            }
        };
        list.addMouseListener(rowMouse);
        list.addMouseMotionListener(rowMouse);
        list.setSelectionModel(new NoSelection());

        callList.setCellRenderer(new CallView());
        callList.setFocusable(false);
        callList.setSelectionModel(new NoSelection());
        callList.getEmptyText().setText("No calls");
        callList.setBorder(JBUI.Borders.empty(0, 4));
        MouseAdapter callMouse = new MouseAdapter() {
            @Override
            public void mousePressed(MouseEvent e) {
                int i = callList.locationToIndex(e.getPoint());
                if (i < 0 || !callList.getCellBounds(i, i).contains(e.getPoint()) || selKey == null) return;
                CallRow c = callRows.get(i);
                if (e.getClickCount() == 2) {
                    callPick.put(selKey, c.call.mid);
                    showTrigger(c.call, e);
                } else if (c.call.mid != null && c.call.mid.equals(callPick.get(selKey))) {
                    callPick.remove(selKey);
                } else {
                    callPick.put(selKey, c.call.mid);
                }
                callList.repaint();
            }

            @Override
            public void mouseMoved(MouseEvent e) {
                int i = callList.locationToIndex(e.getPoint());
                if (i >= 0 && !callList.getCellBounds(i, i).contains(e.getPoint())) i = -1;
                if (i != callHover) {
                    callHover = i;
                    callList.repaint();
                }
            }

            @Override
            public void mouseExited(MouseEvent e) {
                callHover = -1;
                callList.repaint();
            }
        };
        callList.addMouseListener(callMouse);
        callList.addMouseMotionListener(callMouse);
        callList.setToolTipText("Double-click a call to see what triggered it and its reply");

        callsHeader.setFont(JBUI.Fonts.smallFont().deriveFont(Font.BOLD));
        callsHeader.setForeground(UIUtil.getContextHelpForeground());
        callsHeader.setBorder(JBUI.Borders.empty(4, 8, 2, 8));
        callsPane.add(callsHeader, BorderLayout.NORTH);
        callsPane.add(ScrollPaneFactory.createScrollPane(callList, true), BorderLayout.CENTER);

        split.setFirstComponent(ScrollPaneFactory.createScrollPane(list, true));
        add(controls, BorderLayout.NORTH);
        add(split, BorderLayout.CENTER);
        rebuild();
    }

    private Runnable fullView;

    /** What the "Full view" button does (the tool window shows the web dashboard). */
    void onFullView(Runnable r) {
        fullView = r;
    }

    private static JComponent button(String text, String tip, Runnable r) {
        javax.swing.JButton b = new javax.swing.JButton(text);
        b.setFont(JBUI.Fonts.smallFont());
        b.setToolTipText(tip);
        b.putClientProperty("ActionToolbar.smallVariant", true);
        b.setMargin(JBUI.insets(0, 6));
        b.addActionListener(e -> r.run());
        return b;
    }

    private static JBLabel small(JBLabel l) {
        l.setFont(JBUI.Fonts.smallFont());
        l.setForeground(UIUtil.getContextHelpForeground());
        return l;
    }

    /** Starts polling the server at url. */
    void start(String url) {
        api = new Api(url);
        if (timer != null) timer.cancel(false);
        timer = AppExecutorUtil.getAppScheduledExecutorService()
                .scheduleWithFixedDelay(this::poll, 0, REFRESH_SEC, TimeUnit.SECONDS);
    }

    /** Shows why there is no data (the server did not start). */
    void failed(String msg) {
        error = msg;
        list.getEmptyText().setText(msg);
        rebuild();
    }

    void refreshNow() {
        if (api != null) AppExecutorUtil.getAppExecutorService().execute(this::poll);
    }

    String sessionUrl() {
        return api == null ? null : api.base() + (selNode == null ? "" : "/#session=" + Api.enc(selNode.id));
    }

    // ---- data ----

    private synchronized void poll() {
        if (disposed || api == null) return;
        try {
            List<Api.Node> nodes = api.tree(System.currentTimeMillis() - TL);
            onEdt(() -> {
                roots = nodes;
                error = "";
                notifyStates(nodes);
                clamp();
                rebuild();
                loadCalls();
            });
        } catch (Exception e) {
            onEdt(() -> {
                error = "Cannot read the dashboard: " + e.getMessage();
                rebuild();
            });
        }
    }

    private void onEdt(Runnable r) {
        ApplicationManager.getApplication().invokeLater(r, ModalityState.any(), o -> disposed);
    }

    private void save() {
        PropertiesComponent pc = PropertiesComponent.getInstance(project);
        pc.setValue(P + "win", win, 15);
        pc.setValue(P + "pinned", pinned, true);
        pc.setValue(P + "to", String.valueOf(to));
        pc.setValue(P + "only", only, true);
        pc.setValue(P + "closed", String.join("\n", closedGroups), "");
    }

    private long[] span(long now) {
        long hi = pinned ? now : to;
        return new long[]{hi - win * MIN, hi};
    }

    /** Keeps an unpinned span inside the 3 days; back at the right edge it re-pins to now. */
    private void clamp() {
        if (pinned) return;
        long now = System.currentTimeMillis();
        to = Math.max(now - TL + win * MIN, Math.min(now, to));
        if (now - to < TL * 0.01) pinned = true;
    }

    /** The latest activity of beats inside [lo, hi], or 0. */
    private static long lastIn(@Nullable long[][] beats, long lo, long hi, long now) {
        long last = 0;
        if (beats == null) return 0;
        for (long[] b : beats) {
            long e = b[1] == 0 ? now : b[1];
            if (b[0] <= hi && e >= lo) last = Math.max(last, Math.min(e, hi));
        }
        return last;
    }

    private boolean inProject(Api.Node n) {
        String base = project.getBasePath();
        if (base == null || n.dir == null) return false;
        String d = n.dir.replace('\\', '/'), b = base.replace('\\', '/');
        return d.equals(b) || d.startsWith(b + "/");
    }

    private static String projectName(@Nullable String dir) {
        if (dir == null || dir.isBlank()) return "?";
        String d = dir.replace('\\', '/');
        while (d.endsWith("/") && d.length() > 1) d = d.substring(0, d.length() - 1);
        int i = d.lastIndexOf('/');
        return i >= 0 ? d.substring(i + 1) : d;
    }

    /** One shown session: its latest activity in the span and its rows (it, then subagents). */
    private record Shown(long last, Api.Node node, List<Row> rows) {
    }

    /** Rebuilds the rows for the current span from roots, keeping the selection. */
    private void rebuild() {
        long now = System.currentTimeMillis();
        long[] sp = span(now);
        long lo = sp[0], hi = sp[1];
        winLabel.setText(fmtWin(win));
        List<Shown> shown = new ArrayList<>();
        for (Api.Node s : roots) {
            if (only && !inProject(s)) continue;
            List<Row> out = new ArrayList<>();
            long last = rowsOf(s, 0, lo, hi, now, out);
            if (last > 0) shown.add(new Shown(last, s, out));
        }
        shown.sort(Comparator.comparingLong(Shown::last).reversed());
        Map<String, List<Shown>> groups = new LinkedHashMap<>();
        for (Shown s : shown.subList(0, Math.min(50, shown.size()))) {
            groups.computeIfAbsent(s.node.dir == null ? "" : s.node.dir, k -> new ArrayList<>()).add(s);
        }
        List<Row> out = new ArrayList<>();
        Api.Node sel = null;
        for (Map.Entry<String, List<Shown>> g : groups.entrySet()) {
            Row h = new Row();
            h.key = g.getKey();
            h.title = projectName(g.getKey()).toUpperCase(Locale.ROOT);
            h.meta = String.valueOf(g.getValue().size());
            out.add(h);
            if (closedGroups.contains(g.getKey())) continue;
            for (Shown s : g.getValue()) {
                for (Row r : s.rows) {
                    out.add(r);
                    if (r.key.equals(selKey)) sel = r.node;
                }
            }
        }
        rows.clear();
        for (Row r : out) rows.addElement(r);
        if (selKey != null) {
            if (sel != null) selNode = sel;
            if (selNode != null) callsHeader.setText("CALLS · " + selNode.title());
        }
        String proj = only ? " · " + projectName(project.getBasePath()) : "";
        spanLabel.setText(error.isEmpty() ? hhmm(lo) + " – " + (pinned ? "now" : hhmm(hi)) + proj : error);
        spanLabel.setForeground(error.isEmpty() ? UIUtil.getContextHelpForeground() : JBColor.RED);
        timeline.repaint();
        list.repaint();
    }

    /** Adds n's row and those of its subagents active in [lo, hi]; returns n's subtree's latest activity there. */
    private long rowsOf(Api.Node n, int depth, long lo, long hi, long now, List<Row> out) {
        Row r = new Row();
        r.node = n;
        r.depth = depth;
        r.key = (depth == 0 ? "s-" : "a-") + n.id;
        r.title = depth > 0 && n.title == null && !n.agent().isEmpty() ? n.agent() : n.title();
        r.ctx = n.maxctx;
        r.beats = n.beats;
        String st = n.active ? (n.state == null ? "busy" : n.state) : "";
        if (depth > 0) {
            String type = n.agent().equals("general-purpose") ? "" : n.agent();
            r.meta = String.join(" · ", List.of(type, n.active ? "running" : "").stream().filter(x -> !x.isEmpty()).toList());
        } else {
            r.meta = switch (st) {
                case "ask" -> "asks you";
                case "perm" -> "permission";
                default -> "";
            };
            r.metaWarn = !r.meta.isEmpty();
        }
        out.add(r);
        int at = out.size();
        long last = lastIn(n.beats, lo, hi, now);
        record Kid(long last, List<Row> rows) {
        }
        List<Kid> kids = new ArrayList<>();
        for (Api.Node c : n.kids()) {
            List<Row> cr = new ArrayList<>();
            long l = rowsOf(c, depth + 1, lo, hi, now, cr);
            if (l > 0) kids.add(new Kid(l, cr));
        }
        kids.sort(Comparator.comparingLong(Kid::last).reversed()); // newest subagent first
        r.kids = !kids.isEmpty();
        boolean open = !collapsed.contains(n.id);
        r.open = open;
        for (Kid k : kids) {
            last = Math.max(last, k.last);
            if (open) out.addAll(k.rows);
        }
        return last;
    }

    private void select(@Nullable Row r) {
        selKey = r == null ? null : r.key;
        selNode = r == null ? null : r.node;
        callRows.clear();
        if (r == null) {
            split.setSecondComponent(null);
        } else {
            callsHeader.setText("CALLS · " + r.title);
            callList.getEmptyText().setText("Loading…");
            split.setSecondComponent(callsPane);
            loadCalls();
        }
        revalidate();
    }

    /** The selected row's calls, newest first, refreshed with every poll while selected. */
    private void loadCalls() {
        String key = selKey;
        Api.Node n = selNode;
        Api a = api;
        if (key == null || n == null || a == null) return;
        AppExecutorUtil.getAppExecutorService().execute(() -> {
            try {
                Api.Calls c = a.calls(n.id);
                List<CallRow> out = callRows(c);
                onEdt(() -> {
                    if (!key.equals(selKey)) return;
                    callRows.clear();
                    for (CallRow r : out) callRows.addElement(r);
                    callsHeader.setText("CALLS · " + n.title() + "  ·  " + out.size());
                    callList.getEmptyText().setText("No calls");
                });
            } catch (Exception e) {
                onEdt(() -> {
                    if (key.equals(selKey)) callList.getEmptyText().setText("Cannot load calls: " + e.getMessage());
                });
            }
        });
    }

    /** Calls with what each did (its tools, counted) and its context growth over the previous one. */
    private static List<CallRow> callRows(Api.Calls c) {
        Map<String, Map<String, Integer>> tools = new HashMap<>();
        for (Api.Seg s : c.segs) {
            if (s.mid == null || s.name == null || !("tool".equals(s.kind) || "sub".equals(s.kind))) continue;
            tools.computeIfAbsent(s.mid, k -> new LinkedHashMap<>()).merge(s.name, 1, Integer::sum);
        }
        List<Api.Call> calls = new ArrayList<>(c.calls);
        calls.sort(Comparator.comparingLong(x -> x.time));
        List<CallRow> out = new ArrayList<>();
        long prev = -1;
        for (Api.Call call : calls) {
            CallRow r = new CallRow();
            r.call = call;
            r.delta = prev < 0 ? call.ctx : call.ctx - prev;
            if (call.ctx > 0) prev = call.ctx;
            Map<String, Integer> t = call.mid == null ? null : tools.get(call.mid);
            if (t != null && !t.isEmpty()) {
                List<String> parts = new ArrayList<>();
                t.forEach((k, v) -> parts.add(v > 1 ? k + " ×" + v : k));
                r.did = String.join(", ", parts);
            } else {
                r.did = switch (call.hu == null ? "" : call.hu) {
                    case "question" -> "(answer)";
                    case "approval" -> "(approval)";
                    default -> call.ask ? "asks you" : "reply";
                };
            }
            out.add(r);
        }
        java.util.Collections.reverse(out);
        return out;
    }

    private void showTrigger(Api.Call c, MouseEvent e) {
        Api a = api;
        if (a == null || c.mid == null) return;
        AppExecutorUtil.getAppExecutorService().execute(() -> {
            String text;
            try {
                text = triggerText(a.trigger(c.mid));
            } catch (Exception ex) {
                text = "Cannot load the trigger: " + ex.getMessage();
            }
            String t = text;
            onEdt(() -> {
                JBTextArea area = new JBTextArea(t);
                area.setEditable(false);
                area.setLineWrap(true);
                area.setWrapStyleWord(true);
                area.setBorder(JBUI.Borders.empty(6, 8));
                area.setCaretPosition(0);
                var sp = ScrollPaneFactory.createScrollPane(area, true);
                sp.setPreferredSize(new Dimension(Math.max(JBUI.scale(280), callList.getWidth()), JBUI.scale(300)));
                JBPopupFactory.getInstance().createComponentPopupBuilder(sp, area)
                        .setTitle(Fmt.when(c.time) + " · trigger and reply")
                        .setResizable(true).setMovable(true).setRequestFocus(true)
                        .createPopup().showInScreenCoordinates(callList, screen(e));
            });
        });
    }

    private static Point screen(MouseEvent e) {
        Point p = new Point(e.getPoint());
        SwingUtilities.convertPointToScreen(p, e.getComponent());
        return p;
    }

    /** The /api/trigger payload as plain text: what led to the call, then its reply. */
    static String triggerText(JsonObject o) {
        StringBuilder b = new StringBuilder();
        String kind = str(o, "case");
        b.append(switch (kind) {
            case "user" -> "Triggered by the user";
            case "start" -> "Session start";
            case "batch" -> "Same batch as the previous call";
            case "assistant" -> "Continues the AI's work: tool results or a harness message (no human input)";
            default -> kind.isEmpty() ? "Trigger" : kind;
        }).append("\n");
        parts(b, o.has("parts") ? o.getAsJsonArray("parts") : null);
        if (o.has("reply") && o.get("reply").isJsonArray() && !o.getAsJsonArray("reply").isEmpty()) {
            b.append("\n──── Reply ────\n");
            parts(b, o.getAsJsonArray("reply"));
        }
        return b.toString();
    }

    private static void parts(StringBuilder b, @Nullable JsonArray arr) {
        if (arr == null) return;
        for (JsonElement e : arr) {
            if (!e.isJsonObject()) {
                b.append("\n").append(e.isJsonPrimitive() ? e.getAsString() : e.toString()).append("\n");
                continue;
            }
            JsonObject p = e.getAsJsonObject();
            if (p.has("tool")) {
                b.append("\n▸ ").append(str(p, "tool"));
                String st = str(p, "status");
                if (!st.isEmpty()) b.append(" (").append(st).append(")");
                b.append("\n");
                String in = str(p, "input"), out = str(p, "output");
                if (!in.isEmpty()) b.append(in).append(bool(p, "cut_i") ? " …" : "").append("\n");
                if (!out.isEmpty()) b.append("→ ").append(out).append(bool(p, "cut_o") ? " …" : "").append("\n");
            } else if (p.has("text")) {
                b.append("\n").append(str(p, "text")).append(bool(p, "cut") ? " …" : "").append("\n");
            } else {
                b.append("\n").append(p).append("\n");
            }
        }
    }

    private static String str(JsonObject o, String k) {
        JsonElement e = o.get(k);
        if (e == null || e.isJsonNull()) return "";
        return e.isJsonPrimitive() ? e.getAsString() : e.toString();
    }

    private static boolean bool(JsonObject o, String k) {
        JsonElement e = o.get(k);
        return e != null && e.isJsonPrimitive() && e.getAsBoolean();
    }

    // ---- notifications ----

    /** Notifies when an agent starts waiting for the human: a question, a permission, or a finished turn. */
    private void notifyStates(List<Api.Node> nodes) {
        boolean on = PropertiesComponent.getInstance().getBoolean(NOTIFY_KEY, true);
        List<Api.Node> all = new ArrayList<>();
        collect(nodes, all);
        for (Api.Node n : all) {
            String now = n.active && n.state != null ? n.state : "";
            String before = lastState.put(n.id, now);
            if (!on || firstLoad || before == null || before.equals(now) || n.parent instanceof String) continue;
            String what = switch (now) {
                case "ask" -> "asks a question";
                case "perm" -> "needs a permission";
                case "idle" -> "busy".equals(before) ? "finished its turn" : null;
                default -> null;
            };
            if (what == null) continue;
            String key = "s-" + n.id;
            Notification note = NotificationGroupManager.getInstance().getNotificationGroup("AI Sessions")
                    .createNotification(n.title(), n.prov + " " + what,
                            "idle".equals(now) ? NotificationType.INFORMATION : NotificationType.WARNING);
            note.addAction(NotificationAction.createSimpleExpiring("Show", () -> {
                for (int i = 0; i < rows.size(); i++) {
                    if (key.equals(rows.get(i).key)) {
                        select(rows.get(i));
                        list.ensureIndexIsVisible(i);
                        rebuild();
                        return;
                    }
                }
            }));
            note.notify(project);
        }
        firstLoad = false;
    }

    private static void collect(List<Api.Node> ns, List<Api.Node> out) {
        for (Api.Node n : ns) {
            out.add(n);
            collect(n.kids(), out);
        }
    }

    // ---- context menu ----

    private void popup(Row r, MouseEvent e) {
        DefaultActionGroup g = new DefaultActionGroup();
        g.add(new DumbAwareAction("Copy Session ID", null, AllIcons.Actions.Copy) {
            @Override
            public void actionPerformed(@NotNull AnActionEvent ev) {
                CopyPasteManager.getInstance().setContents(new StringSelection(r.node.id));
            }
        });
        g.add(new DumbAwareAction("Open in Browser", null, AllIcons.Ide.External_link_arrow) {
            @Override
            public void actionPerformed(@NotNull AnActionEvent ev) {
                if (api != null) BrowserUtil.browse(api.base() + "/#session=" + Api.enc(r.node.id));
            }
        });
        if (r.depth == 0) {
            g.add(new DumbAwareAction("Export Session…", "Write the session with its subagents to a folder",
                    AllIcons.ToolbarDecorator.Export) {
                @Override
                public void actionPerformed(@NotNull AnActionEvent ev) {
                    export(r.node.id);
                }
            });
        }
        g.addSeparator();
        g.add(new com.intellij.openapi.actionSystem.ToggleAction("Notifications",
                "Notify when an agent asks, needs a permission or finishes", AllIcons.Toolwindows.Notifications) {
            @Override
            public boolean isSelected(@NotNull AnActionEvent ev) {
                return PropertiesComponent.getInstance().getBoolean(NOTIFY_KEY, true);
            }

            @Override
            public void setSelected(@NotNull AnActionEvent ev, boolean state) {
                PropertiesComponent.getInstance().setValue(NOTIFY_KEY, state, true);
            }

            @Override
            public com.intellij.openapi.actionSystem.@NotNull ActionUpdateThread getActionUpdateThread() {
                return com.intellij.openapi.actionSystem.ActionUpdateThread.EDT;
            }
        });
        ActionPopupMenu m = ActionManager.getInstance().createActionPopupMenu("AISessionsTree", g);
        m.setTargetComponent(list);
        m.getComponent().show(list, e.getX(), e.getY());
    }

    private void export(String rootId) {
        if (api == null) return;
        var dir = FileChooser.chooseFile(FileChooserDescriptorFactory.createSingleFolderDescriptor()
                .withTitle("Export Session To"), project, null);
        if (dir == null) return;
        Api a = api;
        AppExecutorUtil.getAppExecutorService().execute(() -> {
            String msg;
            try {
                JsonObject r = a.export(List.of(rootId), dir.getPath());
                msg = r.has("ok") && r.get("ok").getAsBoolean()
                        ? (r.getAsJsonArray("written").isEmpty() ? "Already exported to " : "Exported to ") + dir.getPath()
                        : "Export failed: " + r.get("errors");
            } catch (Exception ex) {
                msg = "Export failed: " + ex.getMessage();
            }
            String m = msg;
            onEdt(() -> Messages.showInfoMessage(project, m, "Export Session"));
        });
    }

    // ---- formats ----

    /** Log slider 0..1000 over 5 min..24 h, minutes rounded coarser as they grow (token-monitor's recWinAt). */
    static int recWinAt(int pos) {
        double m = REC_MIN * Math.pow((double) REC_MAX / REC_MIN, pos / 1000.0);
        int step = m < 60 ? 1 : m < 360 ? 5 : 15;
        return (int) Math.min(REC_MAX, Math.max(REC_MIN, Math.round(m / step) * step));
    }

    static int recSliderPos(int min) {
        return (int) Math.round(Math.log((double) min / REC_MIN) / Math.log((double) REC_MAX / REC_MIN) * 1000);
    }

    static String fmtWin(int m) {
        return m < 60 ? m + "m" : m % 60 != 0 ? (m / 60) + "h" + (m % 60) + "m" : (m / 60) + "h";
    }

    private static final DateTimeFormatter HHMM = DateTimeFormatter.ofPattern("H:mm");
    private static final DateTimeFormatter HMS = DateTimeFormatter.ofPattern("HH:mm:ss");

    private static String hhmm(long ms) {
        return HHMM.format(java.time.Instant.ofEpochMilli(ms).atZone(ZoneId.systemDefault()));
    }

    static String k(long n) {
        return n >= 1000 ? Math.round(n / 1000.0) + "k" : String.valueOf(n);
    }

    private static String sec(long ms) {
        return ms < 60_000 ? String.format(Locale.ROOT, "%.1fs", ms / 1000.0)
                : (ms / 60_000) + "m" + String.format(Locale.ROOT, "%02d", Math.round(ms / 1000.0) % 60);
    }

    private static long parseLong(@Nullable String s, long def) {
        try {
            return s == null ? def : Long.parseLong(s);
        } catch (NumberFormatException e) {
            return def;
        }
    }

    private static @Nullable Color tint(long ctx) {
        return ctx > 300_000 ? TINT_300 : ctx > 200_000 ? TINT_200 : null;
    }

    private static final Map<String, Icon> PROVIDER_ICONS = new HashMap<>();

    private static @Nullable Icon providerIcon(String prov) {
        if (prov == null) return null;
        return PROVIDER_ICONS.computeIfAbsent(prov, p -> {
            try {
                return IconLoader.findIcon("/icons/providers/" + p + ".svg", SessionsPanel.class.getClassLoader());
            } catch (RuntimeException e) {
                return null;
            }
        });
    }

    /** Text clipped to w pixels with an ellipsis. */
    private static String clip(String s, FontMetrics fm, int w) {
        if (s == null) return "";
        if (fm.stringWidth(s) <= w) return s;
        int n = s.length();
        while (n > 0 && fm.stringWidth(s.substring(0, n) + "…") > w) n--;
        return n == 0 ? "" : s.substring(0, n) + "…";
    }

    /** Red bands of the AI calls in [lo, hi] over the width w; overlapping bands merge. */
    private static void paintBands(Graphics2D g, @Nullable long[][] beats, long lo, long hi, long now, int x0, int w, int h) {
        if (beats == null || beats.length == 0) return;
        long[][] bs = beats.clone();
        Arrays.sort(bs, Comparator.comparingLong(b -> b[0]));
        double span = hi - lo, minW = Math.max(1, w * 0.005);
        double ls = -1, le = -1;
        g.setColor(new Color(EKG.getRed(), EKG.getGreen(), EKG.getBlue(), 82));
        for (long[] b : bs) {
            long e = b[1] == 0 ? now : b[1];
            if (e < lo || b[0] > hi) continue;
            double xs = Math.max(0, (b[0] - lo) / span * w), xe = Math.min(w, Math.max(xs + minW, (e - lo) / span * w));
            if (ls >= 0 && xs <= le) {
                le = Math.max(le, xe);
                continue;
            }
            if (ls >= 0) g.fillRect(x0 + (int) ls, 0, Math.max(1, (int) Math.round(le - ls)), h);
            ls = xs;
            le = xe;
        }
        if (ls >= 0) g.fillRect(x0 + (int) ls, 0, Math.max(1, (int) Math.round(le - ls)), h);
    }

    private static void frame(Graphics2D g, int w, int h, boolean selected, boolean hovered) {
        if (selected) {
            g.setColor(SEL);
            g.setStroke(new BasicStroke(JBUIScale.scale(2f)));
            int o = JBUI.scale(1);
            g.drawRoundRect(o, o, w - 2 * o - 1, h - 2 * o - 1, JBUI.scale(6), JBUI.scale(6));
        } else if (hovered) {
            g.setColor(HOVER);
            g.setStroke(new BasicStroke(JBUIScale.scale(1f)));
            g.drawRoundRect(0, 0, w - 1, h - 1, JBUI.scale(6), JBUI.scale(6));
        }
    }

    // ---- rows ----

    private static final class Row {
        String key, title, meta = "";
        boolean metaWarn, kids, open;
        Api.Node node; // null for a project header
        int depth, chevX;
        long ctx;
        long[][] beats;
    }

    private static final class CallRow {
        Api.Call call;
        String did;
        long delta;
    }

    /** List selection is ours (click toggles); the list's own never shows. */
    private static final class NoSelection extends javax.swing.DefaultListSelectionModel {
        @Override
        public void setSelectionInterval(int a, int b) {
        }

        @Override
        public void addSelectionInterval(int a, int b) {
        }
    }

    /** A project header or a session/subagent row, painted like the Herdr panel. */
    private final class RowView extends JComponent implements ListCellRenderer<Row> {
        private Row row;
        private boolean hovered;

        @Override
        public Component getListCellRendererComponent(JList<? extends Row> l, Row value, int index, boolean s, boolean f) {
            row = value;
            hovered = index == hover;
            setFont(l.getFont());
            int h = JBUI.scale(22);
            setPreferredSize(new Dimension(JBUI.scale(100), h));
            return this;
        }

        @Override
        protected void paintComponent(Graphics g0) {
            Graphics2D g = (Graphics2D) g0.create();
            g.setRenderingHint(RenderingHints.KEY_ANTIALIASING, RenderingHints.VALUE_ANTIALIAS_ON);
            g.setRenderingHint(RenderingHints.KEY_TEXT_ANTIALIASING, RenderingHints.VALUE_TEXT_ANTIALIAS_ON);
            int w = getWidth(), h = getHeight(), pad = JBUI.scale(6);
            Color fg = UIUtil.getLabelForeground(), muted = UIUtil.getContextHelpForeground();
            if (row.node == null) {
                Font f = JBUI.Fonts.smallFont().deriveFont(Font.BOLD);
                g.setFont(f);
                FontMetrics fm = g.getFontMetrics();
                int base = h - JBUI.scale(5);
                g.setColor(muted);
                boolean open = !closedGroups.contains(row.key);
                g.drawString(open ? "▾" : "▸", pad, base);
                int cw = fm.stringWidth(row.meta);
                g.drawString(row.meta, w - pad - cw, base);
                int x = pad + JBUI.scale(16);
                g.drawString(clip(row.title, fm, w - x - cw - 2 * pad), x, base);
                g.setColor(JBColor.border());
                g.fillRect(JBUI.scale(2), h - 1, w - JBUI.scale(4), 1);
                g.dispose();
                return;
            }
            long now = System.currentTimeMillis();
            long[] sp = span(now);
            int arc = JBUI.scale(6);
            Color t = tint(row.ctx);
            if (t != null) {
                g.setColor(t);
                g.fillRoundRect(0, 0, w, h, arc, arc);
            }
            java.awt.Shape saved = g.getClip();
            g.clip(new java.awt.geom.RoundRectangle2D.Float(0, 0, w, h, arc, arc));
            paintBands(g, row.beats, sp[0], sp[1], now, 0, w, h);
            g.setClip(saved);
            frame(g, w, h, row.key.equals(selKey), hovered);

            Font font = getFont();
            FontMetrics fm = g.getFontMetrics(font);
            int base = (h + fm.getAscent() - fm.getDescent()) / 2;
            int x = JBUI.scale(8) + row.depth * JBUI.scale(22);
            row.chevX = x;
            g.setFont(font);
            g.setColor(muted);
            if (row.depth > 0 && !row.kids) g.drawString("└", x, base);
            else if (row.kids) g.drawString(row.open ? "▾" : "▸", x, base);
            x += JBUI.scale(14);
            if (row.depth == 0) {
                Icon icon = providerIcon(row.node.prov);
                if (icon != null) {
                    icon.paintIcon(this, g, x, (h - icon.getIconHeight()) / 2);
                    x += icon.getIconWidth() + JBUI.scale(6);
                }
            }
            Font bold = font.deriveFont(Font.BOLD);
            String ctx = k(row.ctx);
            int ctxW = JBUI.scale(40);
            g.setFont(bold);
            g.setColor(fg);
            FontMetrics bm = g.getFontMetrics();
            g.drawString(ctx, w - pad - bm.stringWidth(ctx), base);
            int right = w - pad - ctxW;
            if (!row.meta.isEmpty()) {
                Font sf = JBUI.Fonts.smallFont();
                g.setFont(sf);
                FontMetrics sm = g.getFontMetrics();
                int mw = sm.stringWidth(row.meta);
                g.setColor(row.metaWarn ? WAIT : muted);
                g.drawString(row.meta, right - mw, base);
                right -= mw + JBUI.scale(6);
            }
            Font tf = row.depth == 0 ? bold : font;
            g.setFont(tf);
            g.setColor(fg);
            g.drawString(clip(row.title, g.getFontMetrics(), right - x), x, base);
            g.dispose();
        }
    }

    /** One call: time · trigger mark · what it did · duration · context · growth. */
    private final class CallView extends JComponent implements ListCellRenderer<CallRow> {
        private CallRow row;
        private boolean hovered;

        @Override
        public Component getListCellRendererComponent(JList<? extends CallRow> l, CallRow value, int index, boolean s, boolean f) {
            row = value;
            hovered = index == callHover;
            setPreferredSize(new Dimension(JBUI.scale(100), JBUI.scale(20)));
            return this;
        }

        @Override
        protected void paintComponent(Graphics g0) {
            Graphics2D g = (Graphics2D) g0.create();
            g.setRenderingHint(RenderingHints.KEY_ANTIALIASING, RenderingHints.VALUE_ANTIALIAS_ON);
            int w = getWidth(), h = getHeight(), pad = JBUI.scale(6), arc = JBUI.scale(6);
            Api.Call c = row.call;
            boolean done = c.end > 0 || c.dur > 0;
            Color t = done ? tint(c.ctx) : null;
            if (!done) t = UIUtil.getListSelectionBackground(false);
            if (t != null) {
                g.setColor(t);
                g.fillRoundRect(0, 0, w, h, arc, arc);
            }
            frame(g, w, h, c.mid != null && c.mid.equals(callPick.get(selKey)), hovered);
            Font f = JBUI.Fonts.smallFont();
            g.setFont(f);
            FontMetrics fm = g.getFontMetrics();
            int base = (h + fm.getAscent() - fm.getDescent()) / 2;
            Color fg = UIUtil.getLabelForeground(), muted = UIUtil.getContextHelpForeground();
            int x = pad;
            g.setColor(muted);
            g.drawString(HMS.format(java.time.Instant.ofEpochMilli(c.time).atZone(ZoneId.systemDefault())), x, base);
            x += JBUI.scale(52);
            boolean human = c.hu != null && !c.hu.isEmpty();
            g.setColor(human ? ACCENT : muted);
            g.drawString(human ? "›" : "·", x, base);
            x += JBUI.scale(10);
            // right columns: duration 38 · ctx 34 · delta 40
            int r = w - pad;
            if (done) {
                String d = (row.delta >= 0 ? "+" : "−") + k(Math.abs(row.delta));
                g.setColor(row.delta > 20_000 ? JBColor.RED : muted);
                g.drawString(d, r - fm.stringWidth(d), base);
            }
            r -= JBUI.scale(42);
            if (done) {
                g.setFont(f.deriveFont(Font.BOLD));
                g.setColor(fg);
                String cs = k(c.ctx);
                g.drawString(cs, r - g.getFontMetrics().stringWidth(cs), base);
                g.setFont(f);
            }
            r -= JBUI.scale(38);
            long dur = c.dur > 0 ? c.dur : (c.end > 0 ? c.end - c.time : System.currentTimeMillis() - c.time);
            String ds = sec(Math.max(0, dur));
            g.setColor(muted);
            g.drawString(ds, r - fm.stringWidth(ds), base);
            r -= JBUI.scale(44);
            g.setColor(done ? fg : WAIT);
            g.drawString(clip(done ? row.did : "in flight…", fm, r - x), x, base);
            g.dispose();
        }
    }

    // ---- timeline ----

    private static final String[] DOW = {"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"};

    /** 3 days of activity (calls per 30 min) with the selected span, dragged to move it. */
    private final class Timeline extends JComponent {
        private boolean drag;
        private long grab;

        Timeline() {
            setPreferredSize(new Dimension(JBUI.scale(100), JBUI.scale(30)));
            setMaximumSize(new Dimension(Integer.MAX_VALUE, JBUI.scale(30)));
            setCursor(java.awt.Cursor.getPredefinedCursor(java.awt.Cursor.HAND_CURSOR));
            MouseAdapter m = new MouseAdapter() {
                @Override
                public void mousePressed(MouseEvent e) {
                    long now = System.currentTimeMillis(), pt = at(e, now);
                    long[] sp = span(now);
                    grab = pt >= sp[0] && pt <= sp[1] ? sp[1] - pt : (sp[1] - sp[0]) / 2;
                    drag = true;
                    dragTo(e);
                }

                @Override
                public void mouseDragged(MouseEvent e) {
                    if (drag) dragTo(e);
                }

                @Override
                public void mouseReleased(MouseEvent e) {
                    drag = false;
                    save();
                }
            };
            addMouseListener(m);
            addMouseMotionListener(m);
            setToolTipText("Drag to move the window over the last 3 days; drag to the right edge to follow now");
        }

        private long at(MouseEvent e, long now) {
            return now - TL + (long) ((double) e.getX() / Math.max(1, getWidth()) * TL);
        }

        private void dragTo(MouseEvent e) {
            pinned = false;
            to = at(e, System.currentTimeMillis()) + grab;
            clamp();
            rebuild();
        }

        @Override
        protected void paintComponent(Graphics g0) {
            Graphics2D g = (Graphics2D) g0.create();
            g.setRenderingHint(RenderingHints.KEY_ANTIALIASING, RenderingHints.VALUE_ANTIALIAS_ON);
            int w = getWidth(), h = getHeight(), arc = JBUI.scale(6);
            long now = System.currentTimeMillis(), start = now - TL;
            g.setClip(new java.awt.geom.RoundRectangle2D.Float(0, 0, w, h, arc, arc));
            g.setColor(new JBColor(new Color(0, 0, 0, 14), new Color(255, 255, 255, 18)));
            g.fillRect(0, 0, w, h);
            java.util.function.LongToDoubleFunction x = v -> Math.max(0, Math.min(w, (double) (v - start) / TL * w));
            // day lines and labels
            g.setFont(JBUI.Fonts.miniFont());
            LocalDate d = LocalDate.now();
            for (long m = d.atStartOfDay(ZoneId.systemDefault()).toInstant().toEpochMilli(); m > start; m -= DAY) {
                int xm = (int) x.applyAsDouble(m);
                g.setColor(JBColor.border());
                g.fillRect(xm, 0, 1, h);
                g.setColor(UIUtil.getContextHelpForeground());
                int dow = java.time.Instant.ofEpochMilli(m).atZone(ZoneId.systemDefault()).getDayOfWeek().getValue() - 1;
                g.drawString(DOW[dow], xm + JBUI.scale(3), g.getFontMetrics().getAscent());
            }
            // activity density
            int n = 144;
            long bucket = TL / n;
            int[] counts = new int[n];
            List<Api.Node> all = new ArrayList<>();
            collect(roots, all);
            for (Api.Node node : all) {
                if (only && !inProject(node)) continue;
                if (node.beats == null) continue;
                for (long[] b : node.beats) {
                    int i = (int) Math.floorDiv(b[0] - start, bucket);
                    if (i >= 0 && i < n) counts[i]++;
                }
            }
            int max = 1;
            for (int c : counts) max = Math.max(max, c);
            g.setColor(new Color(EKG.getRed(), EKG.getGreen(), EKG.getBlue(), 115));
            for (int i = 0; i < n; i++) {
                if (counts[i] == 0) continue;
                double bh = Math.max(0.08, Math.sqrt((double) counts[i] / max)) * h;
                int x0 = (int) x.applyAsDouble(start + i * bucket), x1 = (int) Math.ceil(x.applyAsDouble(start + (i + 1) * bucket));
                g.fillRect(x0, (int) (h - bh), Math.max(1, x1 - x0), (int) Math.ceil(bh));
            }
            // selected span
            long[] sp = span(now);
            int a = (int) x.applyAsDouble(sp[0]), b = (int) Math.ceil(x.applyAsDouble(sp[1]));
            g.setColor(new Color(ACCENT.getRed(), ACCENT.getGreen(), ACCENT.getBlue(), 46));
            g.fillRect(a, 0, Math.max(2, b - a), h);
            g.setColor(new Color(ACCENT.getRed(), ACCENT.getGreen(), ACCENT.getBlue(), 204));
            g.setStroke(new BasicStroke(JBUIScale.scale(1.5f)));
            g.drawRect(a, 0, Math.max(2, b - a) - 1, h - 1);
            g.dispose();
        }
    }

    @Override
    public void dispose() {
        disposed = true;
        if (timer != null) timer.cancel(false);
    }
}
