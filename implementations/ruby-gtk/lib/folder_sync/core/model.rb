# frozen_string_literal: true

module FolderSync
  U64_MAX = (1 << 64) - 1

  def self.valid_sha256?(value)
    value.is_a?(String) && value.match?(/\A[0-9a-f]{64}\z/)
  end

  Entry = Struct.new(
    :relative_path, :kind, :size_bytes, :modified_time, :modified_time_subsec_nanos, :sha256,
    keyword_init: true
  ) do
    def initialize(relative_path:, kind:, size_bytes:, modified_time:,
                   modified_time_subsec_nanos: 0, sha256: nil)
      super(
        relative_path: relative_path,
        kind: kind,
        size_bytes: size_bytes,
        modified_time: modified_time,
        modified_time_subsec_nanos: modified_time_subsec_nanos || 0,
        sha256: sha256
      )
    end

    def to_h
      {
        "relative_path" => relative_path,
        "kind" => kind.to_s,
        "size_bytes" => size_bytes,
        "modified_time" => modified_time,
        "modified_time_subsec_nanos" => modified_time_subsec_nanos,
        "sha256" => sha256
      }
    end

    def self.from_h(hash)
      raise SerializationError, "entry must be an object" unless hash.is_a?(Hash)

      kind = hash.fetch("kind").to_s
      raise SerializationError, "unknown entry kind: #{kind}" unless %w[file directory].include?(kind)

      new(
        relative_path: hash.fetch("relative_path"),
        kind: kind.to_sym,
        size_bytes: hash.fetch("size_bytes"),
        modified_time: hash.fetch("modified_time"),
        modified_time_subsec_nanos: hash.fetch("modified_time_subsec_nanos", 0),
        sha256: hash["sha256"]
      )
    rescue KeyError => e
      raise SerializationError, "missing entry field: #{e.message}"
    end
  end

  Issue = Struct.new(:relative_path, :reason, keyword_init: true) do
    def initialize(relative_path: nil, reason:)
      super
    end

    def to_h
      { "relative_path" => relative_path, "reason" => reason }
    end

    def self.from_h(hash)
      raise SerializationError, "issue must be an object" unless hash.is_a?(Hash)

      new(relative_path: hash["relative_path"], reason: hash.fetch("reason"))
    rescue KeyError => e
      raise SerializationError, "missing issue field: #{e.message}"
    end
  end

  Snapshot = Struct.new(:entries, :issues, keyword_init: true) do
    def initialize(entries: [], issues: [])
      super(entries: entries || [], issues: issues || [])
    end

    def to_h
      { "entries" => entries.map(&:to_h), "issues" => issues.map(&:to_h) }
    end

    def self.from_h(hash)
      raise SerializationError, "snapshot must be an object" unless hash.is_a?(Hash)

      entries = hash.fetch("entries")
      issues = hash.fetch("issues")
      raise SerializationError, "entries must be an array" unless entries.is_a?(Array)
      raise SerializationError, "issues must be an array" unless issues.is_a?(Array)

      new(entries: entries.map { |e| Entry.from_h(e) }, issues: issues.map { |i| Issue.from_h(i) })
    rescue KeyError => e
      raise SerializationError, "missing snapshot field: #{e.message}"
    end
  end

  Baseline = Struct.new(:hashes, keyword_init: true) do
    def initialize(hashes: {})
      super(hashes: hashes || {})
    end

    def to_h
      { "hashes" => hashes }
    end

    def self.from_h(hash)
      raise SerializationError, "baseline must be an object" unless hash.is_a?(Hash)

      hashes = hash.fetch("hashes")
      raise SerializationError, "baseline hashes must be an object" unless hashes.is_a?(Hash)

      new(hashes: hashes)
    rescue KeyError => e
      raise SerializationError, "missing baseline field: #{e.message}"
    end
  end

  Operation = Struct.new(:relative_path, :kind, :direction, :bytes, keyword_init: true) do
    def initialize(relative_path:, kind:, direction: nil, bytes: 0)
      super(
        relative_path: relative_path,
        kind: kind,
        direction: direction,
        bytes: bytes
      )
    end

    def to_h
      {
        "relative_path" => relative_path,
        "kind" => kind.to_s,
        "direction" => direction&.to_s,
        "bytes" => bytes
      }
    end

    def self.from_h(hash)
      raise SerializationError, "operation must be an object" unless hash.is_a?(Hash)

      kind = hash.fetch("kind").to_s
      unless %w[copy_new replace create_directory unchanged conflict pending_absence].include?(kind)
        raise SerializationError, "unknown operation kind: #{kind}"
      end

      direction = hash["direction"]
      unless direction.nil? || %w[left_to_right right_to_left].include?(direction.to_s)
        raise SerializationError, "unknown operation direction: #{direction}"
      end

      new(
        relative_path: hash.fetch("relative_path"),
        kind: kind.to_sym,
        direction: direction.nil? ? nil : direction.to_sym,
        bytes: hash.fetch("bytes")
      )
    rescue KeyError => e
      raise SerializationError, "missing operation field: #{e.message}"
    end
  end

  SyncPlan = Struct.new(:operations, :issues, :transfer_bytes, keyword_init: true) do
    def initialize(operations: [], issues: [], transfer_bytes: 0)
      super(operations: operations || [], issues: issues || [], transfer_bytes: transfer_bytes || 0)
    end

    def to_h
      {
        "operations" => operations.map(&:to_h),
        "issues" => issues.map(&:to_h),
        "transfer_bytes" => transfer_bytes
      }
    end

    def self.from_h(hash)
      raise SerializationError, "plan must be an object" unless hash.is_a?(Hash)

      operations = hash.fetch("operations")
      issues = hash.fetch("issues")
      raise SerializationError, "operations must be an array" unless operations.is_a?(Array)
      raise SerializationError, "issues must be an array" unless issues.is_a?(Array)

      new(
        operations: operations.map { |o| Operation.from_h(o) },
        issues: issues.map { |i| Issue.from_h(i) },
        transfer_bytes: hash.fetch("transfer_bytes")
      )
    rescue KeyError => e
      raise SerializationError, "missing plan field: #{e.message}"
    end
  end

  VolumeInfo = Struct.new(
    :identity, :filesystem, :total_bytes, :free_bytes, :available_bytes, :used_bytes,
    keyword_init: true
  ) do
    def to_h
      {
        "identity" => identity,
        "filesystem" => filesystem,
        "total_bytes" => total_bytes,
        "free_bytes" => free_bytes,
        "available_bytes" => available_bytes,
        "used_bytes" => used_bytes
      }
    end
  end

  Profile = Struct.new(
    :id, :left_path, :right_path, :left_volume, :right_volume, :mode,
    keyword_init: true
  ) do
    def initialize(id:, left_path:, right_path:, left_volume:, right_volume:, mode: :one_way)
      mode = (mode || :one_way).to_sym
      raise SerializationError, "unknown mode: #{mode}" unless %i[one_way two_way].include?(mode)

      super(
        id: id,
        left_path: left_path.to_s,
        right_path: right_path.to_s,
        left_volume: left_volume,
        right_volume: right_volume,
        mode: mode
      )
    end

    def to_h
      {
        "id" => id,
        "left_path" => left_path,
        "right_path" => right_path,
        "left_volume" => left_volume,
        "right_volume" => right_volume,
        "mode" => mode.to_s
      }
    end

    def self.from_h(hash)
      raise SerializationError, "profile must be an object" unless hash.is_a?(Hash)

      new(
        id: hash.fetch("id"),
        left_path: hash.fetch("left_path"),
        right_path: hash.fetch("right_path"),
        left_volume: hash.fetch("left_volume"),
        right_volume: hash.fetch("right_volume"),
        mode: hash.fetch("mode", "one_way").to_sym
      )
    rescue KeyError => e
      raise SerializationError, "missing profile field: #{e.message}"
    end
  end

  class VerifiedEntry
    attr_reader :relative_path, :hash

    def initialize(relative_path:, hash:)
      @relative_path = relative_path
      @hash = hash
    end

    def self.matching(path, left, right)
      valid = left.nil? || FolderSync.valid_sha256?(left)
      unless left == right && valid && Planner.valid_path?(path)
        raise Changed, "Baseline entry must be safe and identical on both sides"
      end

      new(relative_path: path, hash: left)
    end

    def ==(other)
      other.is_a?(VerifiedEntry) &&
        relative_path == other.relative_path && hash == other.hash
    end

    private_class_method :new
  end

  JournalIntent = Struct.new(
    :operation_id, :run_id, :relative_path, :temporary_path, :expected_sha256, :stage,
    keyword_init: true
  ) do
    def initialize(operation_id:, run_id:, relative_path:, temporary_path:, expected_sha256:,
                   stage: :intent)
      super(
        operation_id: operation_id,
        run_id: run_id,
        relative_path: relative_path,
        temporary_path: temporary_path,
        expected_sha256: expected_sha256,
        stage: stage.to_sym
      )
    end

    def to_h
      {
        "operation_id" => operation_id,
        "run_id" => run_id,
        "relative_path" => relative_path,
        "temporary_path" => temporary_path,
        "expected_sha256" => expected_sha256,
        "stage" => stage.to_s
      }
    end

    def self.from_h(hash)
      raise SerializationError, "journal intent must be an object" unless hash.is_a?(Hash)

      new(
        operation_id: hash.fetch("operation_id"),
        run_id: hash.fetch("run_id"),
        relative_path: hash.fetch("relative_path"),
        temporary_path: hash.fetch("temporary_path"),
        expected_sha256: hash.fetch("expected_sha256"),
        stage: hash.fetch("stage", "intent").to_sym
      )
    rescue KeyError => e
      raise SerializationError, "missing journal intent field: #{e.message}"
    end
  end

  ItemOutcome = Struct.new(:relative_path, :status, :bytes, :error, keyword_init: true) do
    def initialize(relative_path:, status:, bytes: 0, error: nil)
      super
    end

    def to_h
      {
        "relativePath" => relative_path,
        "status" => status.to_s,
        "bytes" => bytes,
        "error" => error
      }
    end
  end

  RunSummary = Struct.new(:completed, :failed, :skipped, :copied_bytes, :cancelled, keyword_init: true) do
    def initialize(completed: [], failed: [], skipped: [], copied_bytes: 0, cancelled: false)
      super(
        completed: completed || [],
        failed: failed || [],
        skipped: skipped || [],
        copied_bytes: copied_bytes || 0,
        cancelled: cancelled
      )
    end

    def to_h
      {
        "completed" => completed.map(&:to_h),
        "failed" => failed.map(&:to_h),
        "skipped" => skipped.map(&:to_h),
        "copiedBytes" => copied_bytes,
        "cancelled" => cancelled
      }
    end
  end

  ProgressEvent = Struct.new(
    :relative_path, :phase, :bytes_done, :bytes_total, :status,
    keyword_init: true
  ) do
    def initialize(relative_path:, phase:, bytes_done:, bytes_total:, status: nil)
      super
    end

    def to_h
      {
        "relativePath" => relative_path,
        "phase" => phase.to_s,
        "bytesDone" => bytes_done,
        "bytesTotal" => bytes_total,
        "status" => status&.to_s
      }
    end
  end
end
