# frozen_string_literal: true

require "digest"

module FolderSync
  module Windows
    module Scanner
      BLOCK_SIZE = 1024 * 1024
      INTERNAL_DIR = ".folder-sync-lab"
      OWNER_FILE = "owner.json"
      OWNER_VALUE = "folder-sync-lab"

      module_function

      def scan(root, control)
        control.checkpoint
        root.verify_identity(root.identity)
        result = Snapshot.new(entries: [], issues: [])
        root_path = root.path.tr("\\", "/")
        visit(root_path, root_path, control, result)
        root.verify_identity(root.identity)
        result.entries.sort_by! { |entry| entry.relative_path }
        result
      end

      def visit(root, directory, control, result)
        control.checkpoint
        children =
          begin
            Dir.children(directory)
          rescue SystemCallError => e
            report(result, root, directory, e.message)
            return
          end

        children.each do |name|
          control.checkpoint
          child = File.join(directory, name)
          relative = relative_path(root, child)
          if relative.nil? || !relative.valid_encoding?
            report(result, root, child, "Non-Unicode path unsupported")
            next
          end

          attrs = Native.file_attributes(child)
          if attrs.nil?
            report(result, root, child, "Unable to read attributes (Win32 error #{Native.last_error})")
            next
          end

          if directory == root && name.casecmp?(INTERNAL_DIR)
            if (attrs & Native::UNSUPPORTED_MASK) != 0
              report(result, root, child, "Reparse, encrypted, offline or cloud files are unsupported")
            elsif owned_internal_area?(child)
              next
            else
              report(result, root, child, "Reserved internal directory requires an application ownership marker")
            end
            next
          end

          if (attrs & Native::UNSUPPORTED_MASK) != 0
            report(result, root, child, "Reparse, encrypted, offline or cloud files are unsupported")
            next
          end

          stat =
            begin
              File.lstat(child)
            rescue SystemCallError => e
              report(result, root, child, e.message)
              next
            end

          if (attrs & Native::FILE_ATTRIBUTE_DIRECTORY) != 0
            result.entries << Entry.new(
              relative_path: relative,
              kind: :directory,
              size_bytes: 0,
              modified_time: stat.mtime.to_i,
              modified_time_subsec_nanos: stat.mtime.nsec,
              sha256: nil
            )
            visit(root, child, control, result)
          elsif stat.file?
            begin
              result.entries << read_entry(child, relative, stat, attrs, control)
            rescue Cancelled
              raise
            rescue StandardError => e
              report(result, root, child, e.message)
            end
          else
            report(result, root, child, "Not a regular file or directory")
          end
        end
      end

      def read_entry(path, relative, before, attrs_before, control)
        control.checkpoint
        File.open(path, "rb") do |file|
          opened = file.stat
          attrs_opened = Native.file_attributes(path)
          unless opened.file? &&
                 attrs_opened == attrs_before &&
                 (attrs_opened & Native::UNSUPPORTED_MASK).zero? &&
                 same_metadata?(before, opened)
            raise Changed, "Changed since validation: #{relative}"
          end

          digest = Digest::SHA256.new
          bytes = 0
          while (chunk = file.read(BLOCK_SIZE))
            control.checkpoint
            bytes += chunk.bytesize
            digest << chunk
          end

          after = file.stat
          path_after = File.lstat(path)
          attrs_after = Native.file_attributes(path)
          unless bytes == opened.size &&
                 same_metadata?(opened, after) &&
                 same_metadata?(after, path_after) &&
                 attrs_after == attrs_before &&
                 !attrs_after.nil? &&
                 (attrs_after & Native::UNSUPPORTED_MASK).zero?
            raise Changed, "Changed during scan: #{relative}"
          end

          Entry.new(
            relative_path: relative,
            kind: :file,
            size_bytes: bytes,
            modified_time: after.mtime.to_i,
            modified_time_subsec_nanos: after.mtime.nsec,
            sha256: digest.hexdigest
          )
        end
      rescue SystemCallError => e
        raise Changed, e.message
      end

      def same_metadata?(a, b)
        a.size == b.size && a.mtime == b.mtime && a.ctime == b.ctime
      end

      def owned_internal_area?(path)
        content = File.read(File.join(path, OWNER_FILE), encoding: "UTF-8")
        content.strip == OWNER_VALUE
      rescue StandardError
        false
      end

      def relative_path(root, path)
        normalized_root = root.tr("\\", "/")
        normalized_path = path.tr("\\", "/")
        return nil if normalized_path == normalized_root

        prefix = normalized_root.end_with?("/") ? normalized_root : "#{normalized_root}/"
        return nil unless normalized_path.start_with?(prefix)

        relative = normalized_path.delete_prefix(prefix)
        relative.empty? ? nil : relative
      end

      def report(result, root, path, reason)
        result.issues << Issue.new(relative_path: relative_path(root, path), reason: reason.to_s)
      end
    end
  end
end
