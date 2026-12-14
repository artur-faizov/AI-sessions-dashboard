# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
class AiSessionsDashboard < Formula
  desc "Token usage, context size and cost of Claude Code and Codex sessions"
  homepage "https://github.com/artur-faizov/AI-sessions-dashboard"
  version "3.5.0"
  license :cannot_represent

  on_macos do
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.5.0/dashboard-mac-darwin"
      sha256 "92defa356c9b0c2a30a4d48dde557ae89b2c0176f63dda44e0ecfa2680ad4204"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.5.0/dashboard-lin-x64"
      sha256 "4c1d529fa221ac2e8f04e85530265042ca87c35077dec00099932e45c7ce4c0f"
    end
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.5.0/dashboard-lin-arm64"
      sha256 "22c1e4ecaf65d9d028136cc85d997aae0d480ca4f6bd814f0787effab3d853f2"
    end
  end

  def install
    bin.install Dir["dashboard-*"].first => "ai-sessions-dashboard"
  end

  test do
    assert_predicate bin/"ai-sessions-dashboard", :executable?
  end
end
