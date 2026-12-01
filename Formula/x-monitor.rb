# Reference template only — the real formula is written to the tap repo
# (zhangmanman/homebrew-x-monitor/Formula/x-monitor.rb) by goreleaser on each
# release, with real URLs and checksums filled in. Keep this file in sync so
# reviewers can see what will be published.
class XMonitor < Formula
  desc "Push new X posts from monitored accounts to WeCom, Feishu, or any webhook"
  homepage "https://github.com/zhangmanman/x-monitor"
  version "VERSION"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/zhangmanman/x-monitor/releases/download/v#{version}/x-monitor_#{version}_darwin_arm64.tar.gz"
      sha256 "SHA256_DARWIN_ARM64"
    end
    on_intel do
      url "https://github.com/zhangmanman/x-monitor/releases/download/v#{version}/x-monitor_#{version}_darwin_amd64.tar.gz"
      sha256 "SHA256_DARWIN_AMD64"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/zhangmanman/x-monitor/releases/download/v#{version}/x-monitor_#{version}_linux_arm64.tar.gz"
      sha256 "SHA256_LINUX_ARM64"
    end
    on_intel do
      url "https://github.com/zhangmanman/x-monitor/releases/download/v#{version}/x-monitor_#{version}_linux_amd64.tar.gz"
      sha256 "SHA256_LINUX_AMD64"
    end
  end

  def install
    bin.install "x-monitor"
  end

  service do
    run [opt_bin/"x-monitor", "run"]
    keep_alive true
    log_path var/"log/x-monitor.log"
    error_log_path var/"log/x-monitor.log"
  end

  test do
    system "#{bin}/x-monitor", "version"
  end
end
