# frozen_string_literal: true

module FolderSync
  class Error < StandardError; end
  class InvalidRoot < Error; end
  class Unsupported < Error; end
  class Changed < Error; end
  class Cancelled < Error; end
  class DatabaseError < Error; end
  class SerializationError < Error; end
end
