# frozen_string_literal: true

module FolderSync
  module Windows
    module Paths
      class ValidatedRoot
        attr_reader :path, :identity

        def initialize(path:, identity:)
          @path = path
          @identity = identity
        end

        def verify_identity(expected = @identity)
          Paths.verify_components(@path)
          current = Volume.for_path(@path)
          if current.identity != expected || current.identity != @identity
            raise Changed, "Volume identity differs from validated profile"
          end
          nil
        end

        def volume_info
          Volume.info(self)
        end
      end

      ValidatedPair = Struct.new(:left, :right, keyword_init: true)

      module_function

      def validate_pair(left, right)
        left_root = validate_root(left)
        right_root = validate_root(right)
        a = comparable(left_root.path)
        b = comparable(right_root.path)
        identical = begin
          File.identical?(left_root.path, right_root.path)
        rescue StandardError
          false
        end
        if identical || a == b || nested?(a, b) || nested?(b, a)
          raise InvalidRoot, "Roots must be distinct and not nested"
        end

        ValidatedPair.new(left: left_root, right: right_root)
      end

      def validate_root(input)
        raise InvalidRoot, "Root path is empty" if input.nil? || input.to_s.empty?

        raw = input.to_s
        if raw.start_with?("\\\\") || raw.start_with?("//")
          raise Unsupported, "Only local drive-letter roots are supported"
        end

        absolute = File.expand_path(raw)
        unless absolute.match?(/\A[A-Za-z]:[\\\/]/)
          raise Unsupported, "Only local drive-letter roots are supported"
        end

        verify_components(absolute)
        attrs = Native.file_attributes(absolute)
        raise InvalidRoot, "Root does not exist: #{raw}" if attrs.nil?

        unless (attrs & Native::FILE_ATTRIBUTE_DIRECTORY) != 0
          raise InvalidRoot, "Root must be an existing directory: #{raw}"
        end

        canonical = File.realpath(absolute)
        verify_components(canonical)
        info = Volume.for_path(canonical)
        ValidatedRoot.new(path: canonical, identity: info.identity)
      rescue Errno::ENOENT, Errno::EACCES, Errno::EINVAL => e
        raise InvalidRoot, "Root is unavailable: #{e.message}"
      end

      # Reject reparse points in every component of a root path, including the
      # root itself, so a junction alias cannot resolve to another root.
      def verify_components(path)
        normalized = normalize_backslashes(path)
        unless normalized.match?(/\A[A-Za-z]:\\/)
          raise Unsupported, "Only local drive-letter roots are supported"
        end

        ancestors(normalized).each do |component|
          attrs = Native.file_attributes(component)
          raise InvalidRoot, "Root path component does not exist: #{component}" if attrs.nil?

          if (attrs & Native::FILE_ATTRIBUTE_REPARSE_POINT) != 0
            raise InvalidRoot, "Reparse points in the root path are unsupported"
          end
        end
        nil
      end

      def normalize_backslashes(path)
        normalized = path.to_s.tr("/", "\\")
        normalized = normalized[0...-1] while normalized.length > 3 && normalized.end_with?("\\")
        normalized
      end

      def ancestors(normalized)
        drive = normalized[0, 2]
        rest = normalized[3..] || ""
        parts = rest.split("\\").reject(&:empty?)
        result = ["#{drive}\\".tr("/", "\\")]
        current = result.first
        parts.each do |part|
          current = current.end_with?("\\") ? "#{current}#{part}" : "#{current}\\#{part}"
          result << current
        end
        result << normalized unless result.last.casecmp?(normalized)
        result
      end

      def comparable(path)
        normalized = normalize_backslashes(path).downcase
        normalized
      end

      def nested?(child, parent)
        prefix = parent.end_with?("\\") ? parent : "#{parent}\\"
        child.start_with?(prefix)
      end
    end
  end
end
