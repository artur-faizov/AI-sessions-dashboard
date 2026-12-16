# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
class AiSessionsDashboard < Formula
  desc "Token usage, context size and cost of Claude Code and Codex sessions"
  homepage "https://github.com/artur-faizov/AI-sessions-dashboard"
  version "3.5.1"
  license :cannot_represent

  on_macos do
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.5.1/dashboard-mac-darwin"
      sha256 "12c800318563e708838d10ac89c666a88fbe40df9ee8a39ce652b00df26e3f75"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.5.1/dashboard-lin-x64"
      sha256 "54f648a1c95baf30f0a6a88cb2141bf28c1d93fe03ea3c96e62bf0c362218bd7"
    end
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.5.1/dashboard-lin-arm64"
      sha256 "e931226b374783a6176034279e96177318702aa3d2abc9fb46ee69c53ef5b92a"
    end
  end

  def install
    bin.install Dir["dashboard-*"].first => "ai-sessions-dashboard"
  end

  test do
    assert_predicate bin/"ai-sessions-dashboard", :executable?
  end
end
