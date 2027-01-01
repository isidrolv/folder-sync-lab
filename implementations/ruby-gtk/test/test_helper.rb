# frozen_string_literal: true

$LOAD_PATH.unshift(File.expand_path("../lib", __dir__))

require "minitest/autorun"
require "tmpdir"
require "fileutils"
require "json"
require "open3"
require "rbconfig"

require "folder_sync"

module TestSupport
  REPO_ROOT = File.expand_path("../../..", __dir__)
  SPEC_ROOT = File.join(REPO_ROOT, "spec")
end
