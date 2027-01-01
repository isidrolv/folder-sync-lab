# frozen_string_literal: true

$LOAD_PATH.unshift(File.expand_path("../../lib", __dir__))
require "folder_sync"

if ARGV[1]
  FolderSync::Windows::Lock.send(:remove_const, :NAME)
  FolderSync::Windows::Lock.const_set(:NAME, ARGV[1])
end

mode = ARGV[0]
case mode
when "blocked"
  begin
    FolderSync::Windows::Lock.acquire(0)
    warn "unexpectedly acquired"
    exit 2
  rescue FolderSync::Changed
    puts "blocked"
    exit 0
  end
when "acquire"
  guard = FolderSync::Windows::Lock.acquire(0)
  guard.release
  puts "acquired"
  exit 0
when "abandon"
  FolderSync::Windows::Lock.acquire(0)
  puts "abandoning"
  $stdout.flush
  Process.exit!(0)
else
  warn "unknown mode: #{mode.inspect}"
  exit 2
end
