# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
cask "ai-sessions-dashboard" do
  version "3.4.12"
  sha256 "c52bf570eabcc961f64f1a47806735f95568db385b7530accbfe79f9bec65bcd"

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
