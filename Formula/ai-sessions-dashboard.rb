# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
class AiSessionsDashboard < Formula
  desc "Token usage, context size and cost of Claude Code and Codex sessions"
  homepage "https://github.com/artur-faizov/AI-sessions-dashboard"
  version "3.4.13"
  license :cannot_represent

  on_macos do
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.4.13/dashboard-mac-darwin"
      sha256 "9483e34fc3309898d3fb1a5652222bde2425d6c1daac3a620f173a9dacac3fc2"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.4.13/dashboard-lin-x64"
      sha256 "e2f12f04107126e69bf6841eed42dd0d6f110e3e0fe7f3bf1e5af745cf9a3e91"
    end
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.4.13/dashboard-lin-arm64"
      sha256 "582be00f63381ae8e31f4ace971085bf4c6421d05791fa4e3f10479f39eee460"
    end
  end

  def install
    bin.install Dir["dashboard-*"].first => "ai-sessions-dashboard"
  end

  test do
    assert_predicate bin/"ai-sessions-dashboard", :executable?
  end
end
