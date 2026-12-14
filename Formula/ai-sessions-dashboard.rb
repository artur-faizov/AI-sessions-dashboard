# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
class AiSessionsDashboard < Formula
  desc "Token usage, context size and cost of Claude Code and Codex sessions"
  homepage "https://github.com/artur-faizov/AI-sessions-dashboard"
  version "3.4.12"
  license :cannot_represent

  on_macos do
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.4.12/dashboard-mac-darwin"
      sha256 "9f7b70bd1335ab087acf23e2cf31dcf12b7e1b3dcd1c993df43cf58d0e284835"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.4.12/dashboard-lin-x64"
      sha256 "a4e664b7a9b74b46613bd4d1b0326f77dbafe93a3404a1b36408e343f29ecef3"
    end
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.4.12/dashboard-lin-arm64"
      sha256 "847573a8ab22603d1df8403eff2b997b3ff8e096b9c1b1f3cdd0b4341a0e7c08"
    end
  end

  def install
    bin.install Dir["dashboard-*"].first => "ai-sessions-dashboard"
  end

  test do
    assert_predicate bin/"ai-sessions-dashboard", :executable?
  end
end
