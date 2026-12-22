# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
class AiSessionsDashboard < Formula
  desc "Token usage, context size and cost of Claude Code and Codex sessions"
  homepage "https://github.com/artur-faizov/AI-sessions-dashboard"
  version "3.6.3"
  license :cannot_represent

  on_macos do
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.6.3/dashboard-mac-darwin"
      sha256 "59c776e63bfb3f9fc9d225a59e9fa302f771a8ef7ec3f271827381ddd25902ad"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.6.3/dashboard-lin-x64"
      sha256 "441d93e6554902bf103cf20c96af2070a579e5097b08dc811fddb0a4c3edae0d"
    end
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.6.3/dashboard-lin-arm64"
      sha256 "9e7e48b12c665b0893008ebc135d8878227a77d6f0f91093772d450355364a97"
    end
  end

  def install
    bin.install Dir["dashboard-*"].first => "ai-sessions-dashboard"
  end

  test do
    assert_predicate bin/"ai-sessions-dashboard", :executable?
  end
end
