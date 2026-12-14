package arturfaizov.aisessions;

import com.intellij.icons.AllIcons;
import com.intellij.ide.BrowserUtil;
import com.intellij.openapi.Disposable;
import com.intellij.openapi.actionSystem.AnAction;
import com.intellij.openapi.actionSystem.AnActionEvent;
import com.intellij.openapi.application.ApplicationManager;
import com.intellij.openapi.application.ModalityState;
import com.intellij.openapi.project.DumbAware;
import com.intellij.openapi.project.Project;
import com.intellij.openapi.wm.ToolWindow;
import com.intellij.openapi.wm.ToolWindowFactory;
import com.intellij.openapi.util.Disposer;
import com.intellij.ui.components.JBScrollPane;
import com.intellij.ui.content.Content;
import com.intellij.ui.content.ContentFactory;
import com.intellij.ui.content.ContentManager;
import com.intellij.ui.content.ContentManagerEvent;
import com.intellij.ui.content.ContentManagerListener;
import org.jetbrains.annotations.NotNull;

import javax.swing.BorderFactory;
import javax.swing.JComponent;
import javax.swing.JPanel;
import javax.swing.JTextArea;
import java.awt.BorderLayout;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Set;
import java.util.concurrent.CompletionException;

/**
 * The "AI Sessions" tool window: a native "Sessions" tab (tree, calls, triggers, notifications
 * from the server's JSON API) and the full web "Dashboard" (charts, timeline) in JCEF.
 */
public final class DashboardToolWindowFactory implements ToolWindowFactory, DumbAware {
    @Override
    public void createToolWindowContent(@NotNull Project project, @NotNull ToolWindow toolWindow) {
        ContentManager cm = toolWindow.getContentManager();
        // A Remote Development / WSL thin client rebuilds the backend's Swing as its own
        // controls and cannot show custom-painted ones, so the native tab would be blank
        // there. Show only the web dashboard (JCEF is forwarded); the hidden panel still
        // polls the server for the IDE notifications.
        boolean remote = remoteDevHost();
        SessionsPanel sessions = new SessionsPanel(project);
        if (remote) {
            Disposer.register(toolWindow.getDisposable(), sessions);
        } else {
            Content native_ = ContentFactory.getInstance().createContent(sessions, "Sessions", false);
            native_.setDisposer(sessions);
            cm.addContent(native_);
        }

        DashboardPanel web = new DashboardPanel();
        Content webContent = ContentFactory.getInstance().createContent(web, "Dashboard", false);
        webContent.setDisposer(web);
        cm.addContent(webContent);
        if (remote) web.load();
        sessions.onFullView(() -> {
            cm.setSelectedContent(webContent);
            if (!web.loaded()) web.load();
            toolWindow.show();
        });
        // the web page is heavy: load it the first time its tab is shown
        cm.addContentManagerListener(new ContentManagerListener() {
            @Override
            public void selectionChanged(@NotNull ContentManagerEvent event) {
                if (event.getContent() == webContent && webContent.isSelected() && !web.loaded()) web.load();
            }
        });

        toolWindow.setTitleActions(List.of(
                new AnAction("Reload", "Reload the dashboard", AllIcons.Actions.Refresh) {
                    @Override
                    public void actionPerformed(@NotNull AnActionEvent e) {
                        if (remote || webContent.isSelected()) web.load();
                        else sessions.refreshNow();
                    }
                },
                new AnAction("Open in Browser", "Open the dashboard (the selected session) in the system browser",
                        AllIcons.Ide.External_link_arrow) {
                    @Override
                    public void actionPerformed(@NotNull AnActionEvent e) {
                        String u = sessions.sessionUrl();
                        if (u != null) BrowserUtil.browse(u);
                        else DashboardService.getInstance().start().thenAccept(BrowserUtil::browse);
                    }
                }));

        DashboardService.getInstance().start().whenComplete((url, err) ->
                ApplicationManager.getApplication().invokeLater(() -> {
                    if (err == null) {
                        sessions.start(url);
                    } else {
                        Throwable cause = err instanceof CompletionException && err.getCause() != null ? err.getCause() : err;
                        sessions.failed("Dashboard failed to start: " + cause.getMessage());
                    }
                }, ModalityState.any()));
    }

    // The IDE's start commands that run it as a Remote Development / split-mode backend
    // (what the internal AppMode.isRemoteDevHost() checks; there is no public API for it).
    private static final Set<String> REMOTE_HOST_COMMANDS = Set.of(
            "serverMode", "splitMode", "cwmHost", "cwmHostNoLobby", "remoteDevHost", "ijLightHost", "rdserver-headless");

    /** Whether this IDE runs as a Remote Development backend, judged by its start arguments. */
    static boolean remoteDevHost() {
        List<String> args = new ArrayList<>();
        try {
            ProcessHandle.current().info().arguments().ifPresent(a -> args.addAll(Arrays.asList(a)));
        } catch (RuntimeException ignored) {
            // not available on this OS: fall back to sun.java.command
        }
        String command = System.getProperty("sun.java.command");
        if (command != null) args.addAll(Arrays.asList(command.split(" ")));
        for (String a : args) {
            if (REMOTE_HOST_COMMANDS.contains(a)) return true;
        }
        return false;
    }

    private static final class DashboardPanel extends JPanel implements Disposable {
        private BrowserView browser;
        private boolean disposed;
        private boolean loaded;

        DashboardPanel() {
            super(new BorderLayout());
        }

        /** Starts the server if needed and shows (or reloads) the dashboard. */
        boolean loaded() {
            return loaded;
        }

        void load() {
            loaded = true;
            if (browser == null) {
                show(message("Starting dashboard…"));
            }
            DashboardService.getInstance().start().whenComplete((url, err) ->
                    ApplicationManager.getApplication().invokeLater(() -> {
                        if (err != null) {
                            Throwable cause = err instanceof CompletionException && err.getCause() != null
                                    ? err.getCause() : err;
                            show(message("Dashboard failed to start: " + cause.getMessage()));
                            return;
                        }
                        if (!jcefSupported()) {
                            show(message("This IDE has no embedded browser (JCEF).\n"
                                    + "Use the \"Open in Browser\" button above: " + url));
                            return;
                        }
                        if (browser == null) {
                            browser = new BrowserView(this, url);
                        } else {
                            browser.load(url);
                        }
                        show(browser.component());
                    }, ModalityState.any(), o -> disposed));
        }

        /** False when JCEF is missing: its classes then fail to link. */
        private static boolean jcefSupported() {
            try {
                return BrowserView.isSupported();
            } catch (LinkageError e) {
                return false;
            }
        }

        private void show(JComponent c) {
            removeAll();
            add(c, BorderLayout.CENTER);
            revalidate();
            repaint();
        }

        private static JComponent message(String text) {
            JTextArea area = new JTextArea(text);
            area.setEditable(false);
            area.setLineWrap(true);
            area.setWrapStyleWord(true);
            area.setBorder(BorderFactory.createEmptyBorder(8, 8, 8, 8));
            return new JBScrollPane(area);
        }

        @Override
        public void dispose() {
            disposed = true;
        }
    }
}
