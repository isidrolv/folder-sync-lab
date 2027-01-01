# frozen_string_literal: true

require_relative "folder_sync/version"
require_relative "folder_sync/errors"
require_relative "folder_sync/core/model"
require_relative "folder_sync/core/planner"
require_relative "folder_sync/core/scenario"
require_relative "folder_sync/core/control"
require_relative "folder_sync/windows/native"
require_relative "folder_sync/windows/volume"
require_relative "folder_sync/windows/paths"
require_relative "folder_sync/windows/scanner"
require_relative "folder_sync/core/versions"
require_relative "folder_sync/core/store"
require_relative "folder_sync/windows/publish"
require_relative "folder_sync/core/executor"
require_relative "folder_sync/windows/lock"
require_relative "folder_sync/core/cli"

module FolderSync
  module_function

  def plan(left, right, baseline: nil, mode: :one_way)
    Planner.plan(left, right, baseline: baseline, mode: mode)
  end
end
