# frozen_string_literal: true

require "digest"
require "fileutils"
require "securerandom"
require_relative "versions"
require_relative "../windows/native"
require_relative "../windows/publish"

module FolderSync
  Execution = Struct.new(
    :plan, :store, :run_id, :profile_id, :left, :right, :control,
    :source_snapshot, :destination_snapshot,
    keyword_init: true
  ) do
    def initialize(plan:, store:, run_id:, profile_id:, left:, right:, control:,
                   source_snapshot: nil, destination_snapshot: nil)
      super(
        plan: plan,
        store: store,
        run_id: run_id,
        profile_id: profile_id,
        left: left,
        right: right,
        control: control,
        source_snapshot: source_snapshot,
        destination_snapshot: destination_snapshot
      )
    end
  end

  # Copy files from the source root into the destination root following a plan.
  # The destination is never truncated; every file is verified before and after
  # publication; a replaced file keeps its previous version; cancelling leaves
  # the current item untouched and keeps already published items.
  module Executor
    Native = Windows::Native
    Publish = Windows::Publish
    BUFFER_SIZE = 1024 * 1024
    TEMP_PREFIX = ".fsl-tmp-"

    module_function

    def execute(execution, &emit)
      emit ||= proc {}
      unless execution.plan.issues.empty?
        raise Changed, "Plan contains issues; nothing was copied"
      end

      validate_plan_paths!(execution.plan)
      versions = Versions.open(execution.right)
      state = {
        source_entries: snapshot_index(execution.source_snapshot),
        destination_entries: snapshot_index(execution.destination_snapshot)
      }
      summary = RunSummary.new

      execution.plan.operations.each do |operation|
        case operation.kind
        when :unchanged
          summary.skipped << ItemOutcome.new(
            relative_path: operation.relative_path, status: :skipped, bytes: 0, error: nil
          )
          next
        when :conflict, :pending_absence
          summary.skipped << ItemOutcome.new(
            relative_path: operation.relative_path, status: :skipped, bytes: 0,
            error: "Requires manual decision"
          )
          next
        end

        begin
          execution.control.checkpoint
        rescue Cancelled
          summary.cancelled = true
          break
        end

        relative = operation.relative_path
        begin
          bytes =
            if operation.kind == :create_directory
              create_directory_one(execution, state, relative, summary, emit)
            else
              copy_one(execution, state, operation, versions, summary, emit)
            end
          summary.copied_bytes += bytes
        rescue Cancelled
          summary.cancelled = true
          break
        rescue StandardError => e
          summary.failed << ItemOutcome.new(
            relative_path: relative, status: :failed, bytes: 0, error: e.message
          )
        end
      end

      summary
    end

    def validate_plan_paths!(plan)
      plan.operations.each do |operation|
        unless Planner.valid_path?(operation.relative_path)
          raise Changed, "Unsafe operation path: #{operation.relative_path.inspect}"
        end
      end
    end

    def snapshot_index(snapshot)
      return nil if snapshot.nil?

      index = {}
      snapshot.entries.each { |entry| index[entry.relative_path.downcase] = entry }
      index
    end

    def create_directory_one(execution, state, relative, summary, emit)
      execution.control.checkpoint
      source = File.join(execution.left, *relative.split("/"))
      destination = File.join(execution.right, *relative.split("/"))

      source_attrs = Native.file_attributes(source)
      if source_attrs.nil? || (source_attrs & Native::FILE_ATTRIBUTE_DIRECTORY).zero?
        raise Changed, "Source directory missing: #{relative}"
      end
      if (source_attrs & Native::UNSUPPORTED_MASK) != 0
        raise Changed, "Source directory is a reparse point or unsupported: #{relative}"
      end

      if state[:source_entries]
        expected = state[:source_entries][relative.downcase]
        unless expected && expected.kind == :directory
          raise Changed, "Source changed since analysis: #{relative}"
        end
      end

      destination_attrs = Native.file_attributes(destination)
      created = false
      if destination_attrs.nil?
        FileUtils.mkdir_p(destination)
        created = true
      else
        if (destination_attrs & Native::UNSUPPORTED_MASK) != 0
          raise Changed, "Destination directory is a reparse point or unsupported: #{relative}"
        end
        unless (destination_attrs & Native::FILE_ATTRIBUTE_DIRECTORY) != 0
          raise Changed, "Destination is not a directory: #{relative}"
        end
      end

      if created
        source_stat = File.lstat(source)
        preserve_time(source_stat, destination)
      end

      emit.call(ProgressEvent.new(
        relative_path: relative, phase: "completed", bytes_done: 0, bytes_total: 0, status: :completed
      ))
      summary.completed << ItemOutcome.new(
        relative_path: relative, status: :completed, bytes: 0, error: nil
      )
      0
    end

    def copy_one(execution, state, operation, versions, summary, emit)
      relative = operation.relative_path
      control = execution.control
      control.checkpoint
      source = File.join(execution.left, *relative.split("/"))
      destination = File.join(execution.right, *relative.split("/"))

      source_hash, source_stat = hash_source!(source, relative, control)
      if state[:source_entries]
        expected = state[:source_entries][relative.downcase]
        unless expected && expected.kind == :file && expected.sha256 == source_hash &&
               expected.size_bytes == source_stat.size
          raise Changed, "Source changed since analysis: #{relative}"
        end
      end

      fingerprint = validate_destination!(execution, state, operation, relative, destination, control)

      destination_parent = File.dirname(destination)
      FileUtils.mkdir_p(destination_parent)
      temporary_relative = sibling_temporary_relative(relative)
      temporary_path = File.join(execution.right, *temporary_relative.split("/"))
      operation_id = "#{execution.run_id}:#{relative}"
      intent = JournalIntent.new(
        operation_id: operation_id,
        run_id: execution.run_id,
        relative_path: relative,
        temporary_path: temporary_relative,
        expected_sha256: source_hash,
        stage: :intent
      )
      execution.store.record_intent(intent)

      temporary_created = false
      published = false
      begin
        temporary = File.open(
          temporary_path, File::RDWR | File::CREAT | File::EXCL | File::BINARY
        )
        temporary_created = true
        begin
          stream_and_verify!(
            source, temporary, source_hash, operation.bytes, control, emit, relative
          )
          temporary.fsync
        ensure
          temporary.close unless temporary.closed?
        end
        execution.store.advance_intent(operation_id, :intent, :temporary_verified)

        revalidate_source_metadata!(source, source_stat, relative)
        revalidate_destination!(destination, fingerprint, relative, control)

        if fingerprint[:exists]
          versions.retain(relative, destination)
        end
        Publish.publish(temporary_path, destination, replace: operation.kind == :replace)
        temporary_created = false
        published = true
        execution.store.advance_intent(operation_id, :temporary_verified, :published)

        published_hash = hash_file!(destination, control)
        unless published_hash == source_hash
          raise Changed, "Published content differs: #{relative}"
        end
        preserve_time(source_stat, destination)
        verified = VerifiedEntry.matching(relative, source_hash, source_hash)
        execution.store.finalize_intent(operation_id, verified)

        emit.call(ProgressEvent.new(
          relative_path: relative,
          phase: "completed",
          bytes_done: operation.bytes,
          bytes_total: operation.bytes,
          status: :completed
        ))
        summary.completed << ItemOutcome.new(
          relative_path: relative, status: :completed, bytes: operation.bytes, error: nil
        )
        operation.bytes
      rescue Cancelled, StandardError
        unless published
          cleanup_before_publish(
            execution.store, operation_id, temporary_path, temporary_created
          )
        end
        raise
      end
    end

    def hash_source!(source, relative, control)
      attrs_before = Native.file_attributes(source)
      if attrs_before.nil?
        raise Changed, "Source missing or unreadable: #{relative}"
      end
      if (attrs_before & Native::UNSUPPORTED_MASK) != 0
        raise Changed, "Source is a reparse point or unsupported: #{relative}"
      end
      if (attrs_before & Native::FILE_ATTRIBUTE_DIRECTORY) != 0
        raise Changed, "Source is not a regular file: #{relative}"
      end

      before = File.lstat(source)
      raise Changed, "Source is not a regular file: #{relative}" unless before.file?

      digest = Digest::SHA256.new
      control.checkpoint
      File.open(source, "rb") do |file|
        opened = file.stat
        unless opened.file? && same_metadata?(before, opened)
          raise Changed, "Source changed since validation: #{relative}"
        end
        while (chunk = file.read(BUFFER_SIZE))
          control.checkpoint
          digest << chunk
        end
        after = file.stat
        path_after = File.lstat(source)
        attrs_after = Native.file_attributes(source)
        unless same_metadata?(opened, after) &&
               same_metadata?(after, path_after) &&
               attrs_after == attrs_before &&
               !attrs_after.nil? &&
               (attrs_after & Native::UNSUPPORTED_MASK).zero?
          raise Changed, "Source changed while hashing: #{relative}"
        end
        return [digest.hexdigest, after]
      end
    end

    def stream_and_verify!(source, temporary, expected_hash, expected_bytes, control, emit, relative)
      temporary.seek(0, IO::SEEK_END)
      raise Changed, "Temporary destination must be empty" unless temporary.pos.zero?

      temporary.seek(0)
      source_digest = Digest::SHA256.new
      bytes = 0
      File.open(source, "rb") do |input|
        opened = input.stat
        attrs_before = Native.file_attributes(source)
        unless opened.file? && attrs_before && (attrs_before & Native::UNSUPPORTED_MASK).zero?
          raise Changed, "Source changed before copy: #{relative}"
        end

        while (chunk = input.read(BUFFER_SIZE))
          control.checkpoint
          bytes += chunk.bytesize
          if bytes > expected_bytes
            raise Changed, "Source grew after preview: #{relative}"
          end
          temporary.write(chunk)
          source_digest << chunk
          emit.call(ProgressEvent.new(
            relative_path: relative,
            phase: "copying",
            bytes_done: bytes,
            bytes_total: expected_bytes
          ))
        end

        after = input.stat
        path_after = File.lstat(source)
        attrs_after = Native.file_attributes(source)
        unless same_metadata?(opened, after) &&
               same_metadata?(after, path_after) &&
               attrs_after == attrs_before
          raise Changed, "Source changed during copy: #{relative}"
        end
      end

      if bytes != expected_bytes || source_digest.hexdigest != expected_hash
        raise Changed, "Source content changed after preview: #{relative}"
      end

      control.checkpoint
      temporary.flush
      temporary.seek(0)
      verification_digest = Digest::SHA256.new
      verified = 0
      while (chunk = temporary.read(BUFFER_SIZE))
        control.checkpoint
        verified += chunk.bytesize
        if verified > expected_bytes
          raise Changed, "Temporary grew during verification: #{relative}"
        end
        verification_digest << chunk
        emit.call(ProgressEvent.new(
          relative_path: relative,
          phase: "verifying",
          bytes_done: verified,
          bytes_total: expected_bytes
        ))
      end
      if verified != expected_bytes || verification_digest.hexdigest != expected_hash
        raise Changed, "Temporary content failed verification: #{relative}"
      end

      control.checkpoint
      nil
    end

    def validate_destination!(execution, state, operation, relative, destination, control)
      if state[:destination_entries]
        expected = state[:destination_entries][relative.downcase]
        fingerprint = destination_state(destination, relative, control)
        if expected.nil?
          if fingerprint[:exists]
            raise Changed, "Destination changed since analysis: #{relative}"
          end
        elsif expected.kind != :file
          raise Changed, "Destination changed since analysis: #{relative}"
        else
          unless fingerprint[:exists] &&
                 fingerprint[:size] == expected.size_bytes &&
                 fingerprint[:sha256] == expected.sha256
            raise Changed, "Destination changed since analysis: #{relative}"
          end
        end
        if operation.kind == :copy_new && fingerprint[:exists]
          raise Changed, "Destination changed since analysis: #{relative}"
        end
        if operation.kind == :replace && !fingerprint[:exists]
          raise Changed, "Destination missing for replace: #{relative}"
        end
        return fingerprint
      end

      fingerprint = destination_state(destination, relative, control)
      if operation.kind == :copy_new && fingerprint[:exists]
        raise Changed, "Destination appeared after analysis: #{relative}"
      end
      if operation.kind == :replace && !fingerprint[:exists]
        raise Changed, "Destination missing for replace: #{relative}"
      end
      fingerprint
    end

    def revalidate_destination!(destination, fingerprint, relative, control)
      current = destination_state(destination, relative, control)
      return if current == fingerprint

      raise Changed, "Destination changed before publish: #{relative}"
    end

    def destination_state(path, relative, control)
      attrs = Native.file_attributes(path)
      return { exists: false } if attrs.nil?

      if (attrs & Native::UNSUPPORTED_MASK) != 0
        raise Changed, "Destination is a reparse point or unsupported: #{relative}"
      end
      if (attrs & Native::FILE_ATTRIBUTE_DIRECTORY) != 0
        raise Changed, "Destination is a directory: #{relative}"
      end

      stat = File.lstat(path)
      raise Changed, "Destination is not a regular file: #{relative}" unless stat.file?

      {
        exists: true,
        attrs: attrs,
        size: stat.size,
        mtime: stat.mtime,
        ctime: stat.ctime,
        sha256: hash_file!(path, control)
      }
    rescue Errno::ENOENT
      { exists: false }
    end

    def revalidate_source_metadata!(source, expected_stat, relative)
      attrs = Native.file_attributes(source)
      if attrs.nil? || (attrs & Native::UNSUPPORTED_MASK) != 0
        raise Changed, "Source changed before publish: #{relative}"
      end
      current = File.lstat(source)
      unless current.file? && same_metadata?(expected_stat, current)
        raise Changed, "Source changed before publish: #{relative}"
      end
    end

    def hash_file!(path, control = nil)
      digest = Digest::SHA256.new
      File.open(path, "rb") do |file|
        while (chunk = file.read(BUFFER_SIZE))
          control&.checkpoint
          digest << chunk
        end
      end
      digest.hexdigest
    end

    def same_metadata?(a, b)
      a.size == b.size && a.mtime == b.mtime && a.ctime == b.ctime
    end

    def sibling_temporary_relative(relative)
      parent = File.dirname(relative)
      name = "#{TEMP_PREFIX}#{Process.pid}-#{SecureRandom.hex(8)}"
      parent == "." ? name : "#{parent}/#{name}"
    end

    def preserve_time(source_stat, destination)
      File.utime(source_stat.atime, source_stat.mtime, destination)
    rescue StandardError
      nil
    end

    def cleanup_before_publish(store, operation_id, temporary_path, temporary_created)
      if temporary_created
        begin
          File.delete(temporary_path) if File.exist?(temporary_path)
        rescue StandardError
          return
        end
      end
      store.discard_intent(operation_id)
    rescue StandardError
      nil
    end
  end
end
