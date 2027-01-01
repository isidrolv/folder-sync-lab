# frozen_string_literal: true

module FolderSync
  module Windows
    module Volume
      DRIVE_REMOVABLE = 2
      DRIVE_FIXED = 3
      SUPPORTED_FILESYSTEMS = %w[NTFS exFAT].freeze

      module_function

      # Read volume information for an arbitrary local path (CLI, validation, tests).
      def for_path(path)
        read(File.expand_path(path.to_s))
      rescue SystemCallError => e
        raise Error, "Volume information unavailable for #{path}: #{e.message}"
      end

      def info(validated_root)
        validated_root.verify_identity(validated_root.identity)
        read(validated_root.path)
      end

      def read(path)
        mount = Native.volume_path_name(path)
        drive = Native.drive_type(mount)
        unless [DRIVE_REMOVABLE, DRIVE_FIXED].include?(drive)
          raise Unsupported, "Only fixed/removable local volumes are supported"
        end

        guid = Native.volume_name_for_mount_point(mount)
        filesystem, serial = Native.volume_information(mount)
        unless SUPPORTED_FILESYSTEMS.any? { |name| filesystem.casecmp?(name) }
          raise Unsupported, "Unsupported filesystem: #{filesystem}"
        end

        available, total, free = Native.disk_free_space(mount)
        used = total >= free ? total - free : 0
        identity = "#{guid.downcase}:#{format('%08x', serial)}"
        VolumeInfo.new(
          identity: identity,
          filesystem: filesystem,
          total_bytes: total,
          free_bytes: free,
          available_bytes: available,
          used_bytes: used
        )
      end
    end
  end
end
