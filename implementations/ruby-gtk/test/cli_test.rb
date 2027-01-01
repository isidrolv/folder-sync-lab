# frozen_string_literal: true

require_relative "test_helper"
require "digest"

class CliTest < Minitest::Test
  BIN = File.expand_path("../bin/folder-sync-lab", __dir__)
  RUNNER = File.join(__dir__, "support", "cli_runner.rb")

  def setup
    @tmp = Dir.mktmpdir("fsl-cli")
    @left = File.join(@tmp, "origen")
    @right = File.join(@tmp, "destino")
    Dir.mkdir(@left)
    Dir.mkdir(@right)
  end

  def teardown
    FileUtils.remove_entry(@tmp) if @tmp && Dir.exist?(@tmp)
  end

  def shared_mutex_free?
    guard = FolderSync::Windows::Lock.acquire(0)
    guard.release
    true
  rescue FolderSync::Changed
    false
  end

  def run_real_cli(*args)
    Open3.capture3(RbConfig.ruby, BIN, *args)
  end

  def run_cli(*args)
    if shared_mutex_free?
      run_real_cli(*args)
    else
      Open3.capture3(RbConfig.ruby, RUNNER, *args)
    end
  end

  def test_help_and_version
    stdout, stderr, status = run_real_cli("--help")
    assert status.success?, stderr
    assert_includes stdout, "analyze"
    assert_includes stdout, "sync"
    assert_includes stdout, "--json"

    stdout, stderr, status = run_real_cli("--version")
    assert status.success?, stderr
    assert_includes stdout, FolderSync::VERSION
    assert_includes stdout, "folder-sync-lab"
  end

  def test_real_bin_fails_closed_while_shared_mutex_is_held
    guard = nil
    begin
      guard = FolderSync::Windows::Lock.acquire(0)
    rescue FolderSync::Changed
      guard = nil # an external process already owns the shared mutex
    end
    _stdout, stderr, status = run_real_cli("analyze", @left, @right, "--json")
    refute status.success?, "CLI must fail closed while the shared mutex is held"
    assert_includes stderr, "Another synchronization is active"
    assert_equal 1, status.exitstatus
  ensure
    guard&.release
  end

  def test_analyze_json_sync_and_rerun_with_destination_only_preserved
    File.binwrite(File.join(@left, "notas.txt"), "hola")
    FileUtils.mkdir_p(File.join(@left, "vacía", "espacios aquí"))
    File.binwrite(File.join(@left, "vacía", "espacios aquí", "ñ.txt"), "abc")
    File.binwrite(File.join(@left, "same.txt"), "igual")
    File.binwrite(File.join(@right, "same.txt"), "igual")
    File.binwrite(File.join(@right, "solo-destino.txt"), "conservar")

    stdout, stderr, status = run_cli("analyze", @left, @right, "--json")
    assert status.success?, stderr
    analysis = JSON.parse(stdout)
    assert_equal 1, analysis["version"]
    assert_equal "one_way", analysis["mode"]
    assert_includes %w[NTFS exFAT], analysis["left"]["volume"]["filesystem"]
    assert_operator analysis["left"]["volume"]["total_bytes"], :>, 0
    assert_equal analysis["left"]["volume"]["total_bytes"],
                 analysis["left"]["volume"]["free_bytes"] + analysis["left"]["volume"]["used_bytes"]
    operations = analysis["plan"]["operations"]
    notes = operations.find { |op| op["relative_path"] == "notas.txt" }
    assert_equal "copy_new", notes["kind"]
    assert_equal "left_to_right", notes["direction"]
    assert_equal 4, notes["bytes"]
    same = operations.find { |op| op["relative_path"] == "same.txt" }
    assert_equal "unchanged", same["kind"]
    solo = operations.find { |op| op["relative_path"] == "solo-destino.txt" }
    assert_equal "unchanged", solo["kind"]
    assert_equal 7, analysis["plan"]["transfer_bytes"]
    refute File.exist?(File.join(@right, ".folder-sync-lab"))
    refute File.exist?(File.join(@right, "notas.txt"))
    assert_equal "conservar", File.binread(File.join(@right, "solo-destino.txt"))

    db = File.join(@tmp, "state.db")
    stdout, stderr, status = run_cli("sync", @left, @right, "--db", db)
    assert status.success?, stderr
    assert_includes stdout, "completed="
    assert_equal "hola", File.binread(File.join(@right, "notas.txt"))
    assert_equal "abc", File.binread(File.join(@right, "vacía", "espacios aquí", "ñ.txt"))
    assert_equal "igual", File.binread(File.join(@right, "same.txt"))
    assert_equal "conservar", File.binread(File.join(@right, "solo-destino.txt"))
    assert_equal Digest::SHA256.file(File.join(@left, "notas.txt")).hexdigest,
                 Digest::SHA256.file(File.join(@right, "notas.txt")).hexdigest
    assert_equal Digest::SHA256.file(File.join(@left, "vacía", "espacios aquí", "ñ.txt")).hexdigest,
                 Digest::SHA256.file(File.join(@right, "vacía", "espacios aquí", "ñ.txt")).hexdigest
    assert_equal "folder-sync-lab",
                 File.read(File.join(@right, ".folder-sync-lab", "owner.json")).strip
    assert File.exist?(db)

    stdout, stderr, status = run_cli("analyze", @left, @right, "--json")
    assert status.success?, stderr
    second = JSON.parse(stdout)
    assert_equal 0, second["plan"]["transfer_bytes"]
    assert second["plan"]["operations"].all? { |op| op["kind"] == "unchanged" }
    assert second["plan"]["operations"].any? { |op| op["relative_path"] == "solo-destino.txt" }
  end

  def test_plan_issues_block_sync_and_keep_foreign_internal_folder
    File.binwrite(File.join(@left, "a.txt"), "a")
    internal = File.join(@right, ".folder-sync-lab")
    Dir.mkdir(internal)
    File.binwrite(File.join(internal, "user.txt"), "ajeno")
    db = File.join(@tmp, "state.db")

    _stdout, stderr, status = run_cli("sync", @left, @right, "--db", db)
    refute status.success?
    assert_includes stderr, "issues"
    refute File.exist?(File.join(@right, "a.txt"))
    assert_equal "ajeno", File.binread(File.join(internal, "user.txt"))
  end

  def test_rejects_equal_or_nested_roots_and_relative_usage_errors
    _stdout, stderr, status = run_cli("analyze", @left, @left, "--json")
    refute status.success?
    assert_includes stderr, "distinct and not nested"

    _stdout, stderr, status = run_cli("sync", @left)
    assert_equal 2, status.exitstatus
    assert_includes stderr, "requires <left> <right>"
  end
end
