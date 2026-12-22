# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
class AiSessionsDashboard < Formula
  desc "Token usage, context size and cost of Claude Code and Codex sessions"
  homepage "https://github.com/artur-faizov/AI-sessions-dashboard"
  version "3.6.2"
  license :cannot_represent

  on_macos do
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.6.2/dashboard-mac-darwin"
      sha256 "e3ed13ff894e32beb37319e8ced4e4fb6385f1def285060e2b6b21f72ef6279f"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.6.2/dashboard-lin-x64"
      sha256 "9dad14f33682ff1bcf2c7d0e86365cf20c23b1acabc1da732d35bb9b6e6c3a07"
    end
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.6.2/dashboard-lin-arm64"
      sha256 "1620f208b65f4d646abbbea29047e7429438fa6473b7116cf324a93894af2722"
    end
  end

  def install
    bin.install Dir["dashboard-*"].first => "ai-sessions-dashboard"
  end

  test do
    assert_predicate bin/"ai-sessions-dashboard", :executable?
  end
end
