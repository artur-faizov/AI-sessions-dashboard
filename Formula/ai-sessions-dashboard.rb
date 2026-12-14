# Homebrew: brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
# Version and checksums are set by scripts/brew-bump.sh in the release workflow.
class AiSessionsDashboard < Formula
  desc "Token usage, context size and cost of Claude Code and Codex sessions"
  homepage "https://github.com/artur-faizov/AI-sessions-dashboard"
  version "3.4.11"
  license :cannot_represent

  on_macos do
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.4.11/dashboard-mac-darwin"
      sha256 "c635ff8cb9d90a60fd2d1cd4716d76109069e10af190a4bf4a132c60385271bd"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.4.11/dashboard-lin-x64"
      sha256 "a0bb32781e6f196f41fe8163e0437f9f60c861ffd3976f124744091544f2236d"
    end
    on_arm do
      url "https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/v3.4.11/dashboard-lin-arm64"
      sha256 "93ab1d437587721e5dd1a099e286aff5e4a6223582eb7a0b7b4ec559cabd5e77"
    end
  end

  def install
    bin.install Dir["dashboard-*"].first => "ai-sessions-dashboard"
  end

  test do
    assert_predicate bin/"ai-sessions-dashboard", :executable?
  end
end
