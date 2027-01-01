# frozen_string_literal: true

require_relative "lib/folder_sync/version"

Gem::Specification.new do |spec|
  spec.name = "folder_sync_lab"
  spec.version = FolderSync::VERSION
  spec.summary = "Folder Sync Lab — Ruby engine, Windows adapter and CLI"
  spec.description = "Independent Ruby port of Folder Sync Lab: safe one-way folder sync, SHA-256 scanning, SQLite state and CLI."
  spec.authors = ["Folder Sync Lab"]
  spec.license = "GPL-3.0-or-later"
  spec.required_ruby_version = ">= 3.3"
  spec.files = Dir["lib/**/*.rb", "bin/*", "README.md"]
  spec.bindir = "bin"
  spec.executables = ["folder-sync-lab"]
  spec.require_paths = ["lib"]

  spec.add_dependency "fiddle", "~> 1.1"
  spec.add_dependency "json", "~> 2.18"
  spec.add_dependency "sqlite3", "~> 2.9"
  spec.add_development_dependency "minitest", "~> 6.0"
  spec.add_development_dependency "rake", "~> 13.0"
end
