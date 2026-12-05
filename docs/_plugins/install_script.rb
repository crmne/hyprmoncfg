# frozen_string_literal: true

# Serves the repository's install.sh at hyprmoncfg.dev/install, byte for
# byte, so `curl -fsSL https://hyprmoncfg.dev/install | sh` always runs what
# is in this checkout.
module HyprmoncfgInstallScript
  class Script < Jekyll::StaticFile
    def initialize(site, url, source)
      super(site, File.dirname(source), "", File.basename(source))
      @url = url
      @source = source
    end

    def path = @source
    def destination(dest) = File.join(dest, @url)
  end

  class Generator < Jekyll::Generator
    safe true
    priority :lowest

    def generate(site)
      source = File.expand_path("../install.sh", site.source)
      raise "install script #{source} is missing" unless File.file?(source)
      site.static_files << Script.new(site, "install", source)
    end
  end
end
