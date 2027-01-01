# frozen_string_literal: true

module FolderSync
  # Pure planning only: this module never reads or writes a selected folder.
  module Planner
    TEMP_NAME_PATTERN = /\A\.fsl-tmp-\d+-[0-9a-f]{16}\z/
    INVALID_ENTRY_REASON = "Invalid path, content metadata, or case-insensitive duplicate"
    TWO_WAY_BLOCKED_REASON = "Bidirectional planning is not implemented yet; no writes permitted"

    module_function

    def plan(left, right, baseline: nil, mode: :one_way)
      _ = baseline
      mode = mode.to_sym
      raise ArgumentError, "unknown mode: #{mode}" unless %i[one_way two_way].include?(mode)

      result = SyncPlan.new(operations: [], issues: [], transfer_bytes: 0)
      result.issues.concat(left.issues)
      result.issues.concat(right.issues)
      if mode == :two_way
        result.issues << Issue.new(relative_path: nil, reason: TWO_WAY_BLOCKED_REASON)
      end

      a = index(left, result.issues)
      b = index(right, result.issues)
      return result unless result.issues.empty?

      paths = (a.keys | b.keys).sort
      blocked_parents = []
      total = 0

      paths.each do |path|
        next if blocked_parents.any? { |parent| path.start_with?("#{parent}/") }

        source = a[path]
        target = b[path]
        entry = source || target
        child_prefix = "#{path}/"
        implicit_conflict =
          (source && source.kind == :file && b.keys.any? { |key| key.start_with?(child_prefix) }) ||
          (target && target.kind == :file && a.keys.any? { |key| key.start_with?(child_prefix) })

        kind = if implicit_conflict
                 :conflict
               elsif source.nil?
                 :unchanged
               elsif target.nil?
                 source.kind == :directory ? :create_directory : :copy_new
               elsif source.kind != target.kind
                 :conflict
               elsif source.kind == :directory || source.sha256 == target.sha256
                 :unchanged
               else
                 :replace
               end

        blocked_parents << path if kind == :conflict

        writes = %i[copy_new replace create_directory].include?(kind)
        bytes = %i[copy_new replace].include?(kind) ? entry.size_bytes : 0
        total += bytes
        if total > U64_MAX
          return SyncPlan.new(
            operations: [],
            issues: [Issue.new(relative_path: nil, reason: "Transfer byte total exceeds supported range")],
            transfer_bytes: 0
          )
        end

        result.transfer_bytes = total
        result.operations << Operation.new(
          relative_path: entry.relative_path,
          kind: kind,
          direction: writes ? :left_to_right : nil,
          bytes: bytes
        )
      end

      result
    end

    def index(snapshot, issues)
      entries = {}
      snapshot.entries.each do |entry|
        valid_hash = FolderSync.valid_sha256?(entry.sha256)
        valid_metadata =
          case entry.kind
          when :file
            valid_hash && entry.size_bytes.is_a?(Integer) && entry.size_bytes >= 0 && entry.size_bytes <= U64_MAX
          when :directory
            entry.size_bytes == 0 && entry.sha256.nil?
          else
            false
          end
        key = entry.relative_path.to_s.downcase
        duplicate = entries.key?(key)
        entries[key] = entry
        nanos = entry.modified_time_subsec_nanos
        valid_nanos = nanos.is_a?(Integer) && nanos >= 0 && nanos < 1_000_000_000
        if !valid_path?(entry.relative_path) || !valid_metadata || duplicate || !valid_nanos
          issues << Issue.new(relative_path: entry.relative_path, reason: INVALID_ENTRY_REASON)
        end
      end

      entries.each_key do |path|
        parent = path
        while (slash = parent.rindex("/"))
          prefix = parent[0...slash]
          if entries[prefix]&.kind == :file
            issues << Issue.new(relative_path: path, reason: "Snapshot contains a file as an ancestor")
            break
          end
          parent = prefix
        end
      end

      entries
    end

    def valid_hash?(value)
      FolderSync.valid_sha256?(value)
    end

    def valid_path?(path)
      return false unless path.is_a?(String) && !path.empty?

      parts = path.split("/", -1)
      return false if parts.first.casecmp?(".folder-sync-lab")

      parts.all? do |part|
        next false if part.empty? || part == "." || part == ".."
        next false if part.end_with?(".", " ")
        next false if part.each_char.any? { |char| char.match?(/[[:cntrl:]]/) || "\\:<>\"|?*".include?(char) }

        stem = part.split(".", 2).first.to_s.upcase
        next false if %w[CON PRN AUX NUL].include?(stem)
        if stem.length == 4 && (stem.start_with?("COM") || stem.start_with?("LPT")) && ("1".."9").cover?(stem[3])
          next false
        end

        true
      end
    end

    # Temporary files for publication live next to their destination with an
    # exclusive, application-owned name: .fsl-tmp-<pid>-<16 hex>.
    def valid_temporary_path?(path)
      return false unless path.is_a?(String) && valid_path?(path)

      basename = path.split("/").last
      basename.match?(TEMP_NAME_PATTERN)
    end
  end
end
