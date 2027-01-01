# frozen_string_literal: true

# Test-only runner used when an external process holds the shared lab mutex.
# It runs the same CLI code and engine but isolates the mutex name so the
# CLI smoke logic can still execute deterministically.
$LOAD_PATH.unshift(File.expand_path("../../lib", __dir__))
require "folder_sync"

name = ENV.fetch(
  "FOLDER_SYNC_LAB_TEST_LOCK_NAME",
  "Global\\FolderSyncLab.RubyCliTest.#{Process.pid}.#{rand(1_000_000_000)}"
)
FolderSync::Windows::Lock.send(:remove_const, :NAME)
FolderSync::Windows::Lock.const_set(:NAME, name)

exit FolderSync::CLI.run(ARGV)
