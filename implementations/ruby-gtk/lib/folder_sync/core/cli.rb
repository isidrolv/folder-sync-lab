# frozen_string_literal: true

require "json"
require "fileutils"
require "digest"
require "securerandom"
require_relative "../windows/lock"

module FolderSync
  # Command line entry point: analyze and sync with the engine. The engine
  # never invokes Rust or any external synchronization implementation.
  module CLI
    USAGE = <<~TEXT
      Folder Sync Lab — Ruby engine/CLI

      Usage:
        folder-sync-lab analyze <left> <right> [--json]
        folder-sync-lab sync <left> <right> [--db PATH] [--json]
        folder-sync-lab --help
        folder-sync-lab --version

      Commands:
        analyze   Read both folders, hash files and print the one-way plan (no writes)
        sync      Analyze and execute the one-way plan safely (left -> right)

      Options:
        --json     Emit machine-readable JSON
        --db PATH  SQLite state path for sync
                   (default: %LOCALAPPDATA%\\FolderSyncLab\\ruby-gtk\\state.db)
        --help     Show this help
        --version  Show version

      Environment:
        FOLDER_SYNC_LAB_RUBY_DB  Overrides the default SQLite state path
    TEXT

    module_function

    def run(argv, stdout: $stdout, stderr: $stderr)
      args = argv.dup
      if args.empty? || args.include?("--help") || args.include?("-h")
        stdout.puts USAGE
        return 0
      end
      if args.include?("--version") || args.include?("-v")
        stdout.puts "folder-sync-lab #{VERSION} (Ruby #{RUBY_VERSION})"
        return 0
      end

      command = args.shift
      json = false
      db_path = nil
      positionals = []
      until args.empty?
        arg = args.shift
        case arg
        when "--json"
          json = true
        when "--db"
          db_path = args.shift
          raise ArgumentError, "--db requires a path" if db_path.nil? || db_path.empty?
        else
          raise ArgumentError, "Unknown option: #{arg}" if arg.start_with?("--")

          positionals << arg
        end
      end

      case command
      when "analyze"
        raise ArgumentError, "analyze requires <left> <right>" unless positionals.length == 2

        run_analyze(positionals[0], positionals[1], json: json, stdout: stdout)
      when "sync"
        raise ArgumentError, "sync requires <left> <right>" unless positionals.length == 2

        run_sync(positionals[0], positionals[1], json: json, db_path: db_path, stdout: stdout)
      else
        raise ArgumentError, "Unknown command: #{command}"
      end
    rescue ArgumentError => e
      stderr.puts "error: #{e.message}"
      stderr.puts USAGE
      2
    rescue FolderSync::Error, SystemCallError => e
      stderr.puts "error: #{e.message}"
      1
    end

    def run_analyze(left, right, json:, stdout:)
      Windows::Lock.with_lock(0) do
        pair = Windows::Paths.validate_pair(left, right)
        control = RunControl.new
        with_interrupt_cancel(control) do
          left_volume = Windows::Volume.info(pair.left)
          right_volume = Windows::Volume.info(pair.right)
          left_snapshot = Windows::Scanner.scan(pair.left, control)
          right_snapshot = Windows::Scanner.scan(pair.right, control)
          plan = Planner.plan(
            left_snapshot, right_snapshot, baseline: nil, mode: :one_way
          )
          if json
            payload = {
              "version" => 1,
              "mode" => "one_way",
              "left" => { "path" => pair.left.path, "volume" => left_volume.to_h },
              "right" => { "path" => pair.right.path, "volume" => right_volume.to_h },
              "plan" => plan.to_h,
              "summary" => plan_summary(plan)
            }
            stdout.puts JSON.pretty_generate(payload)
          else
            print_analysis(stdout, pair, left_volume, right_volume, plan)
          end
        end
      end
      0
    end

    def run_sync(left, right, json:, db_path:, stdout:)
      exit_code = 0
      Windows::Lock.with_lock(0) do
        pair = Windows::Paths.validate_pair(left, right)
        left_volume = Windows::Volume.info(pair.left)
        right_volume = Windows::Volume.info(pair.right)
        path = db_path || ENV["FOLDER_SYNC_LAB_RUBY_DB"] || default_db_path
        FileUtils.mkdir_p(File.dirname(path))
        store = Store.open(path)
        begin
          profile_id = "cli-#{Digest::SHA256.hexdigest("#{pair.left.path.downcase}|#{pair.right.path.downcase}")[0, 16]}"
          profile = Profile.new(
            id: profile_id,
            left_path: pair.left.path,
            right_path: pair.right.path,
            left_volume: left_volume.identity,
            right_volume: right_volume.identity,
            mode: :one_way
          )
          store.save_profile(profile)
          run_id = "run-#{Time.now.utc.strftime('%Y%m%d%H%M%S')}-#{SecureRandom.hex(4)}"
          store.begin_run(run_id, profile_id)
          control = RunControl.new
          with_interrupt_cancel(control) do
            left_snapshot = Windows::Scanner.scan(pair.left, control)
            right_snapshot = Windows::Scanner.scan(pair.right, control)
            plan = Planner.plan(
              left_snapshot, right_snapshot, baseline: nil, mode: :one_way
            )
            unless plan.issues.empty?
              raise Changed, "Plan contains issues; nothing was copied"
            end

            execution = Execution.new(
              plan: plan,
              store: store,
              run_id: run_id,
              profile_id: profile_id,
              left: pair.left.path,
              right: pair.right.path,
              control: control,
              source_snapshot: left_snapshot,
              destination_snapshot: right_snapshot
            )
            summary = Executor.execute(execution)
            exit_code = summary.failed.empty? && !summary.cancelled ? 0 : 1
            if json
              payload = {
                "version" => 1,
                "mode" => "one_way",
                "profile_id" => profile_id,
                "run_id" => run_id,
                "left" => { "path" => pair.left.path, "volume" => left_volume.to_h },
                "right" => { "path" => pair.right.path, "volume" => right_volume.to_h },
                "plan" => plan.to_h,
                "summary" => summary.to_h
              }
              stdout.puts JSON.pretty_generate(payload)
            else
              print_sync(stdout, summary)
            end
          end
        ensure
          store.close
        end
      end
      exit_code
    end

    def default_db_path
      base = ENV["LOCALAPPDATA"]
      base = File.expand_path("~") if base.nil? || base.empty?
      File.join(base, "FolderSyncLab", "ruby-gtk", "state.db")
    end

    def plan_summary(plan)
      counts = Hash.new(0)
      plan.operations.each { |operation| counts[operation.kind.to_s] += 1 }
      {
        "operations" => plan.operations.length,
        "copy_new" => counts["copy_new"],
        "replace" => counts["replace"],
        "create_directory" => counts["create_directory"],
        "unchanged" => counts["unchanged"],
        "conflict" => counts["conflict"],
        "pending_absence" => counts["pending_absence"],
        "issues" => plan.issues.length,
        "transfer_bytes" => plan.transfer_bytes
      }
    end

    def print_analysis(stdout, pair, left_volume, right_volume, plan)
      stdout.puts "Left:  #{pair.left.path} [#{left_volume.filesystem} total=#{left_volume.total_bytes} free=#{left_volume.free_bytes} used=#{left_volume.used_bytes}]"
      stdout.puts "Right: #{pair.right.path} [#{right_volume.filesystem} total=#{right_volume.total_bytes} free=#{right_volume.free_bytes} used=#{right_volume.used_bytes}]"
      stdout.puts "Mode:  one_way (left -> right)"
      stdout.puts "Operations: #{plan.operations.length}; transfer_bytes: #{plan.transfer_bytes}"
      plan.operations.each do |operation|
        direction = operation.direction || "-"
        stdout.puts format(
          "  %-16s %-14s %10d  %s",
          operation.kind, direction, operation.bytes, operation.relative_path
        )
      end
      stdout.puts "Issues: #{plan.issues.length}"
      plan.issues.each do |issue|
        stdout.puts "  #{issue.relative_path || '(root)'}: #{issue.reason}"
      end
    end

    def print_sync(stdout, summary)
      stdout.puts "Sync summary: completed=#{summary.completed.length} failed=#{summary.failed.length} skipped=#{summary.skipped.length} copied_bytes=#{summary.copied_bytes} cancelled=#{summary.cancelled}"
      summary.completed.each do |outcome|
        stdout.puts "  completed  #{outcome.bytes}  #{outcome.relative_path}"
      end
      summary.failed.each do |outcome|
        stdout.puts "  failed     #{outcome.bytes}  #{outcome.relative_path}  error: #{outcome.error}"
      end
      summary.skipped.each do |outcome|
        detail = outcome.error ? "  (#{outcome.error})" : ""
        stdout.puts "  skipped    0  #{outcome.relative_path}#{detail}"
      end
    end

    def with_interrupt_cancel(control)
      previous = begin
        trap("INT") { control.cancel }
      rescue ArgumentError
        nil
      end
      yield
    ensure
      begin
        trap("INT", previous) if previous
      rescue ArgumentError
        nil
      end
    end
  end
end
