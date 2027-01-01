# frozen_string_literal: true

require "fileutils"
require_relative "../windows/native"

module FolderSync
  # Internal destination area (.folder-sync-lab) with ownership marker and
  # retained previous versions. Never adopts a directory without our marker.
  class Versions
    INTERNAL_DIR = ".folder-sync-lab"
    OWNER_FILE = "owner.json"
    OWNER_VALUE = "folder-sync-lab"
    BLOCK_SIZE = 1024 * 1024

    attr_reader :root, :versions_dir

    def self.open(destination_root)
      new(destination_root)
    end

    def initialize(destination_root)
      @root = File.join(destination_root, INTERNAL_DIR)
      @versions_dir = File.join(@root, "versions")
      marker = File.join(@root, OWNER_FILE)
      if path_exists?(@root)
        verify_owned!(marker)
      else
        begin
          Dir.mkdir(@root)
          Dir.mkdir(@versions_dir)
          File.write(marker, OWNER_VALUE)
        rescue Errno::EEXIST
          verify_owned!(marker)
        end
      end
    end

    # Copy the current destination content into the versions area before it is
    # replaced. Partial backups are removed only if this call created them.
    def retain(relative_path, existing)
      folder = File.join(@versions_dir, *relative_path.split("/"))
      parent = File.dirname(folder)
      FileUtils.mkdir_p(parent)
      name = File.basename(folder)
      stamp = Process.clock_gettime(Process::CLOCK_REALTIME, :nanosecond)
      target = File.join(parent, "#{name}.#{stamp}.bak")
      suffix = 0
      while path_exists?(target)
        suffix += 1
        target = File.join(parent, "#{name}.#{stamp}-#{suffix}.bak")
      end
      copy_exclusive(existing, target)
      target
    end

    def used_bytes
      directory_bytes(@versions_dir)
    end

    private

    def verify_owned!(marker)
      attrs = Windows::Native.file_attributes(@root)
      raise InvalidRoot, "#{INTERNAL_DIR} is unavailable" if attrs.nil?

      if (attrs & Windows::Native::UNSUPPORTED_MASK) != 0
        raise InvalidRoot, "#{INTERNAL_DIR} is a reparse, encrypted, offline or cloud directory"
      end

      unless path_exists?(marker)
        raise InvalidRoot,
              "#{INTERNAL_DIR} exists without an ownership marker; move it aside before synchronizing"
      end

      content = begin
        File.read(marker, encoding: "UTF-8")
      rescue StandardError
        nil
      end
      if content.nil? || content.strip != OWNER_VALUE
        raise InvalidRoot, "#{INTERNAL_DIR} belongs to another application"
      end
    end

    def path_exists?(path)
      File.lstat(path)
      true
    rescue Errno::ENOENT, Errno::ENOTDIR
      false
    end

    def copy_exclusive(existing, target)
      created = false
      begin
        File.open(existing, "rb") do |source|
          File.open(target, File::WRONLY | File::CREAT | File::EXCL | File::BINARY) do |destination|
            created = true
            while (chunk = source.read(BLOCK_SIZE))
              destination.write(chunk)
            end
            destination.flush
            destination.fsync
          end
        end
      rescue StandardError
        if created
          begin
            File.delete(target)
          rescue StandardError
            nil
          end
        end
        raise
      end
      target
    end

    def directory_bytes(directory)
      return 0 unless path_exists?(directory)

      total = 0
      Dir.children(directory).each do |name|
        child = File.join(directory, name)
        attrs = Windows::Native.file_attributes(child)
        next if attrs.nil? || (attrs & Windows::Native::UNSUPPORTED_MASK) != 0

        stat = File.lstat(child)
        if (attrs & Windows::Native::FILE_ATTRIBUTE_DIRECTORY) != 0
          total += directory_bytes(child)
        elsif stat.file?
          total += stat.size
        end
      end
      total
    rescue SystemCallError => e
      raise Error, "Unable to measure retained versions: #{e.message}"
    end
  end
end
