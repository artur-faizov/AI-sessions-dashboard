# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
class AiSessionsDashboard < Formula
  desc "Token usage, context size and cost of Claude Code and Codex sessions"
  homepage "https://github.com/artur-faizov/AI-sessions-dashboard"
  version "3.5.2"
  license :cannot_represent

  on_macos do
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.5.2/dashboard-mac-darwin"
      sha256 "ab13e052cac3c06f558db436287b004c9fce51b88acb1753eb168beba3b5f399"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.5.2/dashboard-lin-x64"
      sha256 "aa821e84b5545c7d3902799360e97ba8fb9b866af671813a85c52970d30e44f7"
    end
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.5.2/dashboard-lin-arm64"
      sha256 "bba91ad5e06255cf0637803be60cf03cf62ed8a299897461a2d018eaf71a4821"
    end
  end

  def install
    bin.install Dir["dashboard-*"].first => "ai-sessions-dashboard"
  end

  test do
    assert_predicate bin/"ai-sessions-dashboard", :executable?
  end
end
