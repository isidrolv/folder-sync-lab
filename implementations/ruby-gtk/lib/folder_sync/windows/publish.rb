# frozen_string_literal: true

require_relative "native"

module FolderSync
  module Windows
    # Publish a verified temporary file on the same volume. Windows replaces the
    # destination with MoveFileExW (never truncating the original first); copy_new
    # deliberately omits REPLACE_EXISTING so a racing destination cannot be lost.
    module Publish
      module_function

      def publish(temporary, destination, replace:)
        Native.move_file_ex(temporary, destination, replace: replace)
        true
      end
    end
  end
end
