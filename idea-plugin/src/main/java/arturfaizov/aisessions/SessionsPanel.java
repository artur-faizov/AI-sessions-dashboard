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
import com.intellij.openapi.actionSystem.ActionToolbar;
import com.intellij.openapi.actionSystem.ActionUpdateThread;
import com.intellij.openapi.actionSystem.AnAction;
import com.intellij.openapi.actionSystem.AnActionEvent;
import com.intellij.openapi.actionSystem.DefaultActionGroup;
import com.intellij.openapi.actionSystem.ToggleAction;
import com.intellij.openapi.application.ApplicationManager;
import com.intellij.openapi.application.ModalityState;
import com.intellij.openapi.fileChooser.FileChooser;
import com.intellij.openapi.fileChooser.FileChooserDescriptorFactory;
import com.intellij.openapi.ide.CopyPasteManager;
import com.intellij.openapi.project.DumbAwareAction;
import com.intellij.openapi.project.Project;
import com.intellij.openapi.ui.Messages;
import com.intellij.openapi.util.IconLoader;
import com.intellij.openapi.vfs.VirtualFile;
import com.intellij.ui.ColoredTableCellRenderer;
import com.intellij.ui.ColoredTreeCellRenderer;
import com.intellij.ui.JBColor;
import com.intellij.ui.OnePixelSplitter;
import com.intellij.ui.PopupHandler;
import com.intellij.ui.ScrollPaneFactory;
import com.intellij.ui.SearchTextField;
import com.intellij.ui.SimpleTextAttributes;
import com.intellij.ui.components.JBLabel;
import com.intellij.ui.components.JBTextArea;
import com.intellij.ui.dualView.TreeTableView;
import com.intellij.ui.table.TableView;
import com.intellij.ui.treeStructure.treetable.ListTreeTableModelOnColumns;
import com.intellij.ui.treeStructure.treetable.TreeTableModel;
import com.intellij.util.concurrency.AppExecutorUtil;
import com.intellij.util.ui.ColumnInfo;
import com.intellij.util.ui.JBUI;
import com.intellij.util.ui.ListTableModel;
import com.intellij.util.ui.UIUtil;
import org.jetbrains.annotations.NotNull;
import org.jetbrains.annotations.Nullable;

import javax.swing.Icon;
import javax.swing.JComponent;
import javax.swing.JPanel;
import javax.swing.JTable;
import javax.swing.JTree;
import javax.swing.ListSelectionModel;
import javax.swing.SwingConstants;
import javax.swing.event.DocumentEvent;
import javax.swing.event.DocumentListener;
import javax.swing.table.DefaultTableCellRenderer;
import javax.swing.table.TableColumn;
import javax.swing.tree.DefaultMutableTreeNode;
import javax.swing.tree.TreeNode;
import javax.swing.tree.TreePath;
import java.awt.BorderLayout;
import java.awt.datatransfer.StringSelection;
import java.awt.event.ComponentAdapter;
import java.awt.event.ComponentEvent;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.TimeUnit;
import java.util.function.Function;

/**
 * Native view of the dashboard: sessions (with subagents) in a tree table, the selected
 * session's AI calls in a table and the selected call's trigger and reply below. Data comes
 * from the bundled server's JSON API and refreshes every few seconds; agents that ask a
 * question, need a permission or finish raise IDE notifications.
 */
final class SessionsPanel extends JPanel implements Disposable {
    private static final long REFRESH_SEC = 5;
    private static final String ACTIVE_ONLY_KEY = "aisessions.activeOnly";
    private static final String NOTIFY_KEY = "aisessions.notify";

    private final Project project;
    private Api api;
    private Api.Prices prices = new Api.Prices();
    private List<Api.Node> roots = List.of();
    private final Map<String, String> lastState = new HashMap<>();
    private boolean firstLoad = true;
    private boolean disposed;
    private boolean rebuilding; // selection events from a refresh are not the user's
    private ScheduledFuture<?> timer;

    // sessions
    private final TreeTableView tree;
    private final ListTreeTableModelOnColumns treeModel;
    private final SearchTextField search = new SearchTextField(false);
    private final JBLabel status = new JBLabel();
    // details of the selected session
    private final JBLabel header = new JBLabel();
    private final ListTableModel<Api.Call> callsModel;
    private final TableView<Api.Call> calls;
    private final JBTextArea trigger = new JBTextArea();
    private String shownSession;
    private String shownCall;
    private final OnePixelSplitter main = new OnePixelSplitter(true, "aisessions.main", 0.5f);

    SessionsPanel(Project project) {
        super(new BorderLayout());
        this.project = project;

        treeModel = new ListTreeTableModelOnColumns(new DefaultMutableTreeNode(), treeColumns());
        tree = new TreeTableView(treeModel);
        tree.setRootVisible(false);
        tree.setTreeCellRenderer(new SessionRenderer());
        tree.getSelectionModel().setSelectionMode(ListSelectionModel.SINGLE_SELECTION);
        tree.getSelectionModel().addListSelectionListener(e -> {
            if (!e.getValueIsAdjusting() && !rebuilding) showSession(selected());
        });
        tree.setAutoResizeMode(JTable.AUTO_RESIZE_SUBSEQUENT_COLUMNS);
        sizeColumns(tree, new int[]{0, 150, 64, 64, 70, 56, 70});
        PopupHandler.installPopupMenu(tree, sessionActions(), "AISessionsTree");

        callsModel = new ListTableModel<>(callColumns());
        calls = new TableView<>(callsModel);
        calls.setShowGrid(false);
        calls.setStriped(true);
        calls.getSelectionModel().setSelectionMode(ListSelectionModel.SINGLE_SELECTION);
        calls.getSelectionModel().addListSelectionListener(e -> {
            if (!e.getValueIsAdjusting()) showCall();
        });
        calls.getEmptyText().setText("Select a session");
        sizeColumns(calls, new int[]{70, 150, 64, 56, 72, 72, 56, 64, 64, 110});

        trigger.setEditable(false);
        trigger.setLineWrap(true);
        trigger.setWrapStyleWord(true);
        trigger.setBorder(JBUI.Borders.empty(6, 8));
        trigger.getEmptyText().setText("Select a call to see what triggered it");
        trigger.setFont(UIUtil.getLabelFont());

        header.setBorder(JBUI.Borders.empty(4, 8));
        status.setBorder(JBUI.Borders.empty(2, 8));
        status.setForeground(UIUtil.getContextHelpForeground());

        JPanel top = new JPanel(new BorderLayout());
        top.add(toolbar(), BorderLayout.NORTH);
        top.add(ScrollPaneFactory.createScrollPane(tree, true), BorderLayout.CENTER);

        OnePixelSplitter detail = new OnePixelSplitter(true, "aisessions.detail", 0.6f);
        detail.setFirstComponent(ScrollPaneFactory.createScrollPane(calls, true));
        detail.setSecondComponent(ScrollPaneFactory.createScrollPane(trigger, true));
        JPanel bottom = new JPanel(new BorderLayout());
        bottom.add(header, BorderLayout.NORTH);
        bottom.add(detail, BorderLayout.CENTER);

        main.setFirstComponent(top);
        main.setSecondComponent(bottom);
        add(main, BorderLayout.CENTER);
        add(status, BorderLayout.SOUTH);

        // side by side when the tool window is wide (bottom dock), stacked when it is tall
        addComponentListener(new ComponentAdapter() {
            @Override
            public void componentResized(ComponentEvent e) {
                boolean vertical = getHeight() > getWidth() * 0.8;
                if (main.getOrientation() != vertical) main.setOrientation(vertical);
            }
        });

        search.addDocumentListener(new DocumentListener() {
            @Override
            public void insertUpdate(DocumentEvent e) {
                rebuild();
            }

            @Override
            public void removeUpdate(DocumentEvent e) {
                rebuild();
            }

            @Override
            public void changedUpdate(DocumentEvent e) {
                rebuild();
            }
        });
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
        status.setText(msg);
        tree.getEmptyText().setText(msg);
    }

    void refreshNow() {
        if (api != null) AppExecutorUtil.getAppExecutorService().execute(this::poll);
    }

    String sessionUrl() {
        Api.Node n = selected();
        return api == null ? null : api.base() + (n == null ? "" : "/#session=" + Api.enc(n.id));
    }

    // ---- data ----

    private synchronized void poll() {
        if (disposed || api == null) return;
        try {
            Api.Prices p;
            try {
                p = api.prices();
            } catch (Exception e) {
                p = prices; // an older server without /api/prices
            }
            List<Api.Node> nodes = api.tree();
            Api.Prices fp = p;
            onEdt(() -> {
                prices = fp;
                roots = nodes;
                notifyStates(nodes);
                rebuild();
                status.setText("Updated " + Fmt.when(System.currentTimeMillis()) + " · " + api.base());
                if (shownSession != null) reloadCalls(false);
            });
        } catch (Exception e) {
            onEdt(() -> status.setText("Cannot read the dashboard: " + e.getMessage()));
        }
    }

    private void onEdt(Runnable r) {
        ApplicationManager.getApplication().invokeLater(r, ModalityState.any(), o -> disposed);
    }

    /** Rebuilds the tree from roots, keeping the expanded rows and the selection. */
    private void rebuild() {
        rebuilding = true;
        try {
            rebuildTree();
        } finally {
            rebuilding = false;
        }
        Api.Node n = selected();
        if (n != null) showSession(n); // header with fresh numbers; calls only reload on a new session
        else if (shownSession != null) showSession(null);
    }

    private void rebuildTree() {
        String sel = selected() == null ? null : selected().id;
        Set<String> expanded = new HashSet<>();
        JTree t = tree.getTree();
        for (int i = 0; i < t.getRowCount(); i++) {
            TreePath p = t.getPathForRow(i);
            if (t.isExpanded(p)) expanded.add(nodeOf(p.getLastPathComponent()).id);
        }

        String q = search.getText().trim().toLowerCase(Locale.ROOT);
        boolean activeOnly = PropertiesComponent.getInstance().getBoolean(ACTIVE_ONLY_KEY, false);
        DefaultMutableTreeNode root = new DefaultMutableTreeNode();
        List<Api.Node> sorted = new ArrayList<>(roots);
        sorted.sort(Comparator.comparingLong((Api.Node n) -> n.updated).reversed());
        for (Api.Node n : sorted) {
            if (activeOnly && !anyActive(n)) continue;
            DefaultMutableTreeNode tn = build(n, q);
            if (tn != null) {
                root.add(tn);
            }
        }
        treeModel.setRoot(root); // in place: keeps the renderer, listeners and column widths
        tree.getEmptyText().setText(roots.isEmpty() ? "No sessions found" : "No sessions match");

        for (int i = 0; i < t.getRowCount(); i++) {
            TreePath p = t.getPathForRow(i);
            Api.Node n = nodeOf(p.getLastPathComponent());
            if (expanded.contains(n.id) || (firstLoad && n.active && !n.kids().isEmpty())) t.expandPath(p);
        }
        firstLoad = false;
        if (sel != null) select(sel);
    }

    private static boolean anyActive(Api.Node n) {
        if (n.active) return true;
        for (Api.Node c : n.kids()) if (anyActive(c)) return true;
        return false;
    }

    /** The node with the children that match q; null when neither it nor any child does. */
    private static DefaultMutableTreeNode build(Api.Node n, String q) {
        boolean self = q.isEmpty() || (n.title() + " " + n.id + " " + n.dir + " " + n.model() + " " + n.agent())
                .toLowerCase(Locale.ROOT).contains(q);
        DefaultMutableTreeNode tn = new DefaultMutableTreeNode(n);
        List<Api.Node> kids = new ArrayList<>(n.kids());
        kids.sort(Comparator.comparingLong(k -> k.created));
        for (Api.Node c : kids) {
            DefaultMutableTreeNode ct = build(c, self ? "" : q);
            if (ct != null) tn.add(ct);
        }
        return self || tn.getChildCount() > 0 ? tn : null;
    }

    private static Api.Node nodeOf(Object o) {
        return (Api.Node) ((DefaultMutableTreeNode) o).getUserObject();
    }

    private @Nullable Api.Node selected() {
        int row = tree.getSelectedRow();
        if (row < 0) return null;
        TreePath p = tree.getTree().getPathForRow(row);
        return p == null ? null : nodeOf(p.getLastPathComponent());
    }

    private void select(String id) {
        JTree t = tree.getTree();
        DefaultMutableTreeNode root = (DefaultMutableTreeNode) treeModel.getRoot();
        for (var e = root.depthFirstEnumeration(); e.hasMoreElements(); ) {
            TreeNode tn = e.nextElement();
            if (tn != root && id.equals(nodeOf(tn).id)) {
                TreePath p = new TreePath(((DefaultMutableTreeNode) tn).getPath());
                t.expandPath(p.getParentPath());
                int row = t.getRowForPath(p);
                if (row >= 0) {
                    tree.getSelectionModel().setSelectionInterval(row, row);
                    tree.scrollRectToVisible(tree.getCellRect(row, 0, true));
                }
                return;
            }
        }
    }

    // ---- details ----

    private void showSession(@Nullable Api.Node n) {
        if (n == null) {
            shownSession = null;
            header.setText("");
            callsModel.setItems(new ArrayList<>());
            calls.getEmptyText().setText("Select a session");
            trigger.setText("");
            return;
        }
        header.setText("<html><b>" + esc(n.title()) + "</b> &nbsp;<font color='" + hex(UIUtil.getContextHelpForeground()) + "'>"
                + esc(n.prov) + " · " + esc(n.model()) + (n.agent().isEmpty() ? "" : " · " + esc(n.agent()))
                + " · " + esc(n.dir) + " · started " + Fmt.when(n.created) + " · " + Fmt.money(prices.node(n))
                + "</font></html>");
        if (!n.id.equals(shownSession)) {
            shownSession = n.id;
            shownCall = null;
            callsModel.setItems(new ArrayList<>());
            calls.getEmptyText().setText("Loading…");
            trigger.setText("");
            reloadCalls(true);
        }
    }

    private void reloadCalls(boolean fresh) {
        String sid = shownSession;
        Api a = api;
        if (sid == null || a == null) return;
        AppExecutorUtil.getAppExecutorService().execute(() -> {
            try {
                Api.Calls c = a.calls(sid);
                onEdt(() -> {
                    if (!sid.equals(shownSession)) return;
                    String keep = shownCall;
                    callsModel.setItems(new ArrayList<>(c.calls));
                    calls.getEmptyText().setText("No AI calls");
                    if (keep != null) {
                        for (int i = 0; i < calls.getRowCount(); i++) {
                            if (keep.equals(callsModel.getItem(calls.convertRowIndexToModel(i)).mid)) {
                                calls.getSelectionModel().setSelectionInterval(i, i);
                                break;
                            }
                        }
                    } else if (fresh) {
                        showPrompt(a, sid);
                    }
                });
            } catch (Exception e) {
                onEdt(() -> {
                    if (sid.equals(shownSession)) calls.getEmptyText().setText("Cannot load calls: " + e.getMessage());
                });
            }
        });
    }

    private void showPrompt(Api a, String sid) {
        AppExecutorUtil.getAppExecutorService().execute(() -> {
            try {
                List<String> texts = a.prompt(sid);
                onEdt(() -> {
                    if (sid.equals(shownSession) && shownCall == null && !texts.isEmpty()) {
                        trigger.setText("Prompt\n\n" + String.join("\n\n", texts));
                        trigger.setCaretPosition(0);
                    }
                });
            } catch (Exception ignored) {
                // the prompt is optional
            }
        });
    }

    private void showCall() {
        int row = calls.getSelectedRow();
        if (row < 0) return;
        Api.Call c = callsModel.getItem(calls.convertRowIndexToModel(row));
        if (c.mid == null || c.mid.equals(shownCall)) return;
        shownCall = c.mid;
        Api a = api;
        trigger.setText("Loading…");
        AppExecutorUtil.getAppExecutorService().execute(() -> {
            String text;
            try {
                text = triggerText(a.trigger(c.mid));
            } catch (Exception e) {
                text = "Cannot load the trigger: " + e.getMessage();
            }
            String t = text;
            onEdt(() -> {
                if (c.mid.equals(shownCall)) {
                    trigger.setText(t);
                    trigger.setCaretPosition(0);
                }
            });
        });
    }

    /** The /api/trigger payload as plain text: what led to the call, then its reply. */
    static String triggerText(JsonObject o) {
        StringBuilder b = new StringBuilder();
        String kind = str(o, "case");
        b.append(switch (kind) {
            case "user" -> "Triggered by the user";
            case "start" -> "Session start";
            case "batch" -> "Same batch as the previous call";
            case "assistant" -> "Triggered by the previous call's tools";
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
            String id = n.id;
            Notification note = NotificationGroupManager.getInstance().getNotificationGroup("AI Sessions")
                    .createNotification(n.title(), n.prov + " " + what,
                            "idle".equals(now) ? NotificationType.INFORMATION : NotificationType.WARNING);
            note.addAction(NotificationAction.createSimpleExpiring("Show", () -> select(id)));
            note.notify(project);
        }
    }

    private static void collect(List<Api.Node> ns, List<Api.Node> out) {
        for (Api.Node n : ns) {
            out.add(n);
            collect(n.kids(), out);
        }
    }

    // ---- actions ----

    private JComponent toolbar() {
        DefaultActionGroup g = new DefaultActionGroup();
        g.add(new ToggleAction("Active Only", "Show only sessions that are running now", AllIcons.Actions.Execute) {
            @Override
            public boolean isSelected(@NotNull AnActionEvent e) {
                return PropertiesComponent.getInstance().getBoolean(ACTIVE_ONLY_KEY, false);
            }

            @Override
            public void setSelected(@NotNull AnActionEvent e, boolean state) {
                PropertiesComponent.getInstance().setValue(ACTIVE_ONLY_KEY, state, false);
                rebuild();
            }

            @Override
            public @NotNull ActionUpdateThread getActionUpdateThread() {
                return ActionUpdateThread.EDT;
            }
        });
        g.add(new ToggleAction("Notifications", "Notify when an agent asks, needs a permission or finishes",
                AllIcons.Toolwindows.Notifications) {
            @Override
            public boolean isSelected(@NotNull AnActionEvent e) {
                return PropertiesComponent.getInstance().getBoolean(NOTIFY_KEY, true);
            }

            @Override
            public void setSelected(@NotNull AnActionEvent e, boolean state) {
                PropertiesComponent.getInstance().setValue(NOTIFY_KEY, state, true);
            }

            @Override
            public @NotNull ActionUpdateThread getActionUpdateThread() {
                return ActionUpdateThread.EDT;
            }
        });
        g.add(new DumbAwareAction("Expand All", null, AllIcons.Actions.Expandall) {
            @Override
            public void actionPerformed(@NotNull AnActionEvent e) {
                JTree t = tree.getTree();
                for (int i = 0; i < t.getRowCount(); i++) t.expandRow(i);
            }
        });
        g.add(new DumbAwareAction("Collapse All", null, AllIcons.Actions.Collapseall) {
            @Override
            public void actionPerformed(@NotNull AnActionEvent e) {
                JTree t = tree.getTree();
                for (int i = t.getRowCount() - 1; i >= 0; i--) t.collapseRow(i);
            }
        });
        ActionToolbar tb = ActionManager.getInstance().createActionToolbar("AISessionsToolbar", g, true);
        tb.setTargetComponent(this);
        JPanel p = new JPanel(new BorderLayout());
        p.add(search, BorderLayout.CENTER);
        p.add(tb.getComponent(), BorderLayout.EAST);
        p.setBorder(JBUI.Borders.empty(2, 4));
        return p;
    }

    private DefaultActionGroup sessionActions() {
        DefaultActionGroup g = new DefaultActionGroup();
        g.add(new DumbAwareAction("Copy Session ID", null, AllIcons.Actions.Copy) {
            @Override
            public void actionPerformed(@NotNull AnActionEvent e) {
                Api.Node n = selected();
                if (n != null) CopyPasteManager.getInstance().setContents(new StringSelection(n.id));
            }
        });
        g.add(new DumbAwareAction("Open in Browser", null, AllIcons.Ide.External_link_arrow) {
            @Override
            public void actionPerformed(@NotNull AnActionEvent e) {
                String u = sessionUrl();
                if (u != null) BrowserUtil.browse(u);
            }
        });
        g.add(new DumbAwareAction("Export Session…", "Write the session with its subagents to a folder",
                AllIcons.ToolbarDecorator.Export) {
            @Override
            public void actionPerformed(@NotNull AnActionEvent e) {
                exportSelected();
            }
        });
        return g;
    }

    private void exportSelected() {
        Api.Node n = selected();
        if (n == null || api == null) return;
        JTree t = tree.getTree();
        TreePath p = t.getPathForRow(tree.getSelectedRow());
        String rootId = nodeOf(p.getPathComponent(1)).id; // export works on top-level sessions
        VirtualFile dir = FileChooser.chooseFile(FileChooserDescriptorFactory.createSingleFolderDescriptor()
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

    // ---- columns and renderers ----

    private ColumnInfo<?, ?>[] treeColumns() {
        return new ColumnInfo[]{
                new ColumnInfo<DefaultMutableTreeNode, Object>("Session") {
                    @Override
                    public Object valueOf(DefaultMutableTreeNode n) {
                        return n;
                    }

                    @Override
                    public Class<?> getColumnClass() {
                        return TreeTableModel.class;
                    }
                },
                text("Model", n -> n.model()),
                num("Context", n -> Fmt.tokens(n.maxctx), "Largest context of a call"),
                num("Tokens", n -> Fmt.tokens(n.subtree == null ? 0 : n.subtree.total()), "All tokens, subagents included"),
                num("Cost", n -> Fmt.money(prices.node(n)), "Estimated, subagents included; prices from the dashboard settings"),
                num("Time", n -> Fmt.duration(n.dur), "How long the session ran"),
                num("Updated", n -> Fmt.ago(n.updated, System.currentTimeMillis()), null),
        };
    }

    private static ColumnInfo<DefaultMutableTreeNode, String> text(String name, Function<Api.Node, String> f) {
        return new ColumnInfo<>(name) {
            @Override
            public String valueOf(DefaultMutableTreeNode n) {
                return n.getUserObject() instanceof Api.Node x ? f.apply(x) : "";
            }
        };
    }

    private static ColumnInfo<DefaultMutableTreeNode, String> num(String name, Function<Api.Node, String> f, String tip) {
        return new ColumnInfo<>(name) {
            @Override
            public String valueOf(DefaultMutableTreeNode n) {
                return n.getUserObject() instanceof Api.Node x ? f.apply(x) : "";
            }

            @Override
            public @Nullable String getTooltipText() {
                return tip;
            }

            @Override
            public javax.swing.table.TableCellRenderer getRenderer(DefaultMutableTreeNode n) {
                return RIGHT;
            }
        };
    }

    private static final DefaultTableCellRenderer RIGHT = new DefaultTableCellRenderer();

    static {
        RIGHT.setHorizontalAlignment(SwingConstants.RIGHT);
    }

    private ColumnInfo<?, ?>[] callColumns() {
        return new ColumnInfo[]{
                callCol("Time", c -> Fmt.when(c.time), c -> c.time),
                callCol("Model", c -> c.model == null ? "" : c.model, c -> c.model == null ? "" : c.model),
                callCol("Context", c -> Fmt.tokens(c.ctx), c -> c.ctx),
                callCol("In", c -> Fmt.tokens(c.in), c -> c.in),
                callCol("Cache read", c -> Fmt.tokens(c.cr), c -> c.cr),
                callCol("Cache write", c -> Fmt.tokens(c.cw), c -> c.cw),
                callCol("Out", c -> Fmt.tokens(c.out + c.reason), c -> c.out + c.reason),
                callCol("Cost", c -> Fmt.money(prices.call(c)), c -> prices.call(c)),
                callCol("Duration", c -> Fmt.duration(c.dur), c -> c.dur),
                new ColumnInfo<Api.Call, Api.Call>("Trigger") {
                    @Override
                    public Api.Call valueOf(Api.Call c) {
                        return c;
                    }

                    @Override
                    public javax.swing.table.TableCellRenderer getRenderer(Api.Call c) {
                        return TRIGGER;
                    }
                },
        };
    }

    private static <T extends Comparable<T>> ColumnInfo<Api.Call, String> callCol(String name, Function<Api.Call, String> f,
                                                                                  Function<Api.Call, T> key) {
        boolean right = !name.equals("Model") && !name.equals("Time");
        return new ColumnInfo<>(name) {
            @Override
            public String valueOf(Api.Call c) {
                return f.apply(c);
            }

            @Override
            public Comparator<Api.Call> getComparator() {
                return Comparator.comparing(key);
            }

            @Override
            public javax.swing.table.TableCellRenderer getRenderer(Api.Call c) {
                return right ? RIGHT : null;
            }
        };
    }

    private static final ColoredTableCellRenderer TRIGGER = new ColoredTableCellRenderer() {
        @Override
        protected void customizeCellRenderer(@NotNull JTable table, @Nullable Object value, boolean selected,
                                             boolean hasFocus, int row, int column) {
            if (!(value instanceof Api.Call c)) return;
            String hu = c.hu == null ? "" : c.hu;
            switch (hu) {
                case "text" -> {
                    setIcon(AllIcons.General.User);
                    append("you");
                }
                case "question" -> {
                    setIcon(AllIcons.General.QuestionDialog);
                    append("answer");
                }
                case "approval" -> {
                    setIcon(AllIcons.Actions.Checked);
                    append("approval");
                }
                case "image" -> {
                    setIcon(AllIcons.FileTypes.Image);
                    append("image");
                }
                default -> append("", SimpleTextAttributes.GRAYED_ATTRIBUTES);
            }
            if (c.ask) append(hu.isEmpty() ? "asks you" : " · asks you", SimpleTextAttributes.GRAYED_ATTRIBUTES);
        }
    };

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

    /** Provider icon, title and live state of a session. */
    private static final class SessionRenderer extends ColoredTreeCellRenderer {
        private static final SimpleTextAttributes BUSY = new SimpleTextAttributes(SimpleTextAttributes.STYLE_BOLD,
                new JBColor(0x2E7D32, 0x81C784));
        private static final SimpleTextAttributes WAIT = new SimpleTextAttributes(SimpleTextAttributes.STYLE_BOLD,
                new JBColor(0xC77C02, 0xE0AF68));

        @Override
        public void customizeCellRenderer(@NotNull JTree tree, Object value, boolean selected, boolean expanded,
                                          boolean leaf, int row, boolean hasFocus) {
            if (!(value instanceof DefaultMutableTreeNode d) || !(d.getUserObject() instanceof Api.Node n)) return;
            Icon icon = providerIcon(n.prov);
            setIcon(icon != null ? icon : AllIcons.Nodes.Console);
            String st = n.active ? (n.state == null ? "busy" : n.state) : "";
            append(n.title(), n.active ? SimpleTextAttributes.REGULAR_BOLD_ATTRIBUTES : SimpleTextAttributes.REGULAR_ATTRIBUTES);
            if (!n.agent().isEmpty() && n.parent instanceof String) {
                append("  " + n.agent(), SimpleTextAttributes.GRAYED_ATTRIBUTES);
            }
            switch (st) {
                case "busy" -> append("  ● working", BUSY);
                case "ask" -> append("  ? asks you", WAIT);
                case "perm" -> append("  ! needs permission", WAIT);
                case "idle" -> append("  ✓ your turn", SimpleTextAttributes.GRAYED_BOLD_ATTRIBUTES);
                default -> {
                }
            }
            setToolTipText(n.id + (n.dir == null || n.dir.isEmpty() ? "" : " · " + n.dir));
        }
    }

    /** Fixed widths for the given columns; a 0 width column takes what is left. */
    private static void sizeColumns(JTable t, int[] w) {
        for (int i = 0; i < w.length && i < t.getColumnCount(); i++) {
            TableColumn c = t.getColumnModel().getColumn(i);
            if (w[i] == 0) {
                c.setPreferredWidth(JBUI.scale(400));
                c.setMinWidth(JBUI.scale(160));
                continue;
            }
            c.setPreferredWidth(JBUI.scale(w[i]));
            c.setMinWidth(JBUI.scale(Math.min(w[i], 48)));
            c.setMaxWidth(JBUI.scale(w[i] * 2));
        }
    }

    private static String esc(String s) {
        if (s == null) return "";
        return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;");
    }

    private static String hex(java.awt.Color c) {
        return String.format("#%02x%02x%02x", c.getRed(), c.getGreen(), c.getBlue());
    }

    @Override
    public void dispose() {
        disposed = true;
        if (timer != null) timer.cancel(false);
    }
}
