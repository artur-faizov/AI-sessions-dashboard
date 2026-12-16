# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
cask "ai-sessions-dashboard" do
  version "3.5.2"
  sha256 "8ce2cb475883e218930a7dfe5b9c32ad46613ba02eb3baed6e88135281d6ff3c"

  url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v#{version}/ai-sessions-dashboard-mac.zip"
  name "AI Sessions Dashboard"
  desc "Token usage, context size and cost of Claude Code and Codex sessions"
  homepage "https://github.com/artur-faizov/AI-sessions-dashboard"

  depends_on arch: :arm64
  depends_on :macos

  app "AI Sessions Dashboard.app"

  # The app is not notarized; without this macOS refuses to open it.
  postflight do
    system_command "/usr/bin/xattr",
                   args: ["-dr", "com.apple.quarantine", "#{appdir}/AI Sessions Dashboard.app"]
  end

  uninstall quit: "io.github.artur-faizov.ai-sessions-dashboard"

  zap trash: "~/Library/Logs/AISessionsDashboard.log"
end
