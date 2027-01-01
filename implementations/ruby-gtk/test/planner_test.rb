# frozen_string_literal: true

require_relative "test_helper"

class PlannerTest < Minitest::Test
  def file(path, hash_char = "a", time = 1, size: 4)
    FolderSync::Entry.new(
      relative_path: path,
      kind: :file,
      size_bytes: size,
      modified_time: time,
      sha256: hash_char * 64
    )
  end

  def directory(path)
    FolderSync::Entry.new(
      relative_path: path,
      kind: :directory,
      size_bytes: 0,
      modified_time: 0,
      sha256: nil
    )
  end

  def snapshot(entries, issues = [])
    FolderSync::Snapshot.new(entries: entries, issues: issues)
  end

  def plan(left, right, mode: :one_way, baseline: nil)
    FolderSync::Planner.plan(snapshot(left), snapshot(right), baseline: baseline, mode: mode)
  end

  def test_one_way_retains_destination_only
    result = plan([], [file("keep.txt", "a", 1)])
    assert_equal 1, result.operations.length
    assert_equal :unchanged, result.operations[0].kind
    assert_nil result.operations[0].direction
    assert_equal 0, result.transfer_bytes
  end

  def test_one_way_source_wins_even_if_destination_is_newer
    result = plan([file("x.txt", "a", 1)], [file("x.txt", "b", 99)])
    assert_equal :replace, result.operations[0].kind
    assert_equal :left_to_right, result.operations[0].direction
    assert_equal 4, result.operations[0].bytes
    assert_equal 4, result.transfer_bytes
  end

  def test_same_size_time_different_hash_is_changed
    result = plan([file("x.txt", "a", 1)], [file("x.txt", "b", 1)])
    assert_equal :replace, result.operations[0].kind
  end

  def test_identical_content_is_unchanged_despite_timestamp
    result = plan([file("x.txt", "a", 1)], [file("x.txt", "a", 99)])
    assert_equal :unchanged, result.operations[0].kind
    assert_equal 0, result.transfer_bytes
  end

  def test_new_file_counts_bytes_with_unicode_path
    result = plan([file("日本語/x.txt", "a", 1)], [])
    assert_equal :copy_new, result.operations[0].kind
    assert_equal :left_to_right, result.operations[0].direction
    assert_equal 4, result.transfer_bytes
  end

  def test_empty_directory_is_created
    result = plan([directory("empty")], [])
    assert_equal :create_directory, result.operations[0].kind
    assert_equal :left_to_right, result.operations[0].direction
    assert_equal 0, result.operations[0].bytes
    assert_equal 0, result.transfer_bytes
  end

  def test_file_directory_collision_is_conflict
    result = plan([file("folder", "a", 1)], [directory("folder")])
    assert_equal :conflict, result.operations[0].kind
    assert_nil result.operations[0].direction
    assert_equal 0, result.transfer_bytes
  end

  def test_unsafe_or_reserved_paths_block_plan
    %w[../escape].concat([
      "C:/absolute", "a\\b", "/root", "a/../b", "NUL.txt", "a.", ".folder-sync-lab/data", "a//b",
      "CON", "com1.txt", "LPT9", "bad:name", "trailing ", "line\nbreak"
    ]).each do |path|
      result = plan([file(path, "a", 1)], [])
      refute_empty result.issues, "accepted #{path.inspect}"
      assert_empty result.operations, "planned writes for #{path.inspect}"
      assert_equal 0, result.transfer_bytes
    end
  end

  def test_case_collision_within_snapshot_blocks_plan
    result = plan([file("A.txt", "a", 1), file("a.txt", "b", 1)], [])
    refute_empty result.issues
    assert_empty result.operations
  end

  def test_windows_case_match_is_not_a_second_file
    result = plan([file("A.txt", "a", 1)], [file("a.txt", "b", 1)])
    assert_equal 1, result.operations.length
    assert_equal :replace, result.operations[0].kind
  end

  def test_invalid_timestamp_fraction_blocks_plan
    entry = file("x.txt", "a", 1)
    entry.modified_time_subsec_nanos = 1_000_000_000
    result = plan([entry], [])
    refute_empty result.issues
    assert_empty result.operations
  end

  def test_missing_or_malformed_hash_blocks_plan
    missing = file("x.txt", "a", 1)
    missing.sha256 = nil
    uppercase = file("x.txt", "A", 1)
    short = file("x.txt", "a", 1)
    short.sha256 = "abc"
    [missing, uppercase, short].each do |entry|
      result = plan([entry], [])
      refute_empty result.issues, "accepted hash #{entry.sha256.inspect}"
      assert_empty result.operations
    end
  end

  def test_directory_with_size_or_hash_is_invalid
    bad_size = directory("d1")
    bad_size.size_bytes = 1
    hashed = directory("d2")
    hashed.sha256 = "a" * 64
    [bad_size, hashed].each do |entry|
      result = plan([entry], [])
      refute_empty result.issues
      assert_empty result.operations
    end
  end

  def test_scanner_issue_blocks_writes
    left = snapshot([file("x.txt", "a", 1)], [FolderSync::Issue.new(relative_path: "locked", reason: "access denied")])
    result = FolderSync::Planner.plan(left, FolderSync::Snapshot.new, baseline: nil, mode: :one_way)
    assert_equal 1, result.issues.length
    assert_empty result.operations
  end

  def test_unfinished_two_way_never_falls_back_to_one_way
    result = plan([file("x", "a", 1)], [], mode: :two_way)
    refute_empty result.issues
    assert_empty result.operations
    assert_equal 0, result.transfer_bytes
  end

  def test_conflicting_parent_never_plans_child_write
    result = plan([directory("parent"), file("parent/child", "a", 1)], [file("parent", "b", 1)])
    assert_equal 1, result.operations.length
    assert_equal :conflict, result.operations[0].kind
    assert_equal 0, result.transfer_bytes
  end

  def test_implicit_source_directory_conflicts_with_destination_file
    result = plan([file("parent/child.txt", "a", 1)], [file("parent", "b", 1)])
    assert_equal 1, result.operations.length
    assert_equal :conflict, result.operations[0].kind
    assert_equal 0, result.transfer_bytes
  end

  def test_source_file_conflicts_with_implicit_destination_directory
    result = plan([file("parent", "a", 1)], [file("parent/child.txt", "b", 1)])
    assert_equal 1, result.operations.length
    assert_equal :conflict, result.operations[0].kind
    assert_equal 0, result.transfer_bytes
  end

  def test_inconsistent_snapshot_blocks_writes
    result = plan([file("parent", "a", 1), file("parent/child", "b", 1)], [])
    refute_empty result.issues
    assert_empty result.operations
  end

  def test_byte_total_overflow_blocks_writes
    first = file("first", "a", 1)
    first.size_bytes = FolderSync::U64_MAX
    result = plan([first, file("second", "a", 1)], [])
    refute_empty result.issues
    assert_empty result.operations
    assert_equal 0, result.transfer_bytes
  end

  def test_plan_serializes_with_contract_keys
    result = plan([file("x.txt", "a", 1)], [file("x.txt", "b", 2)])
    hash = result.to_h
    assert_equal %w[operations issues transfer_bytes], hash.keys
    operation = hash["operations"][0]
    assert_equal %w[relative_path kind direction bytes], operation.keys
    assert_equal "replace", operation["kind"]
    assert_equal "left_to_right", operation["direction"]
  end
end
