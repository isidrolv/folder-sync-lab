# frozen_string_literal: true

require_relative "test_helper"
require_relative "support/win32_helpers"

class ScannerTest < Minitest::Test
  Paths = FolderSync::Windows::Paths
  Scanner = FolderSync::Windows::Scanner
  Volume = FolderSync::Windows::Volume
  Helpers = TestSupport::Win32Helpers

  def setup
    @tmp = Dir.mktmpdir("fsl-scan")
    @left = File.join(@tmp, "left")
    @right = File.join(@tmp, "right")
    Dir.mkdir(@left)
    Dir.mkdir(@right)
  end

  def teardown
    if @tmp && Dir.exist?(@tmp)
      FileUtils.remove_entry(@tmp)
    end
  rescue StandardError => e
    warn "scanner test cleanup warning: #{e.message}"
  end

  def pair
    Paths.validate_pair(@left, @right)
  end

  def test_reject_same_or_nested_root
    child = File.join(@left, "child")
    Dir.mkdir(child)
    assert_raises(FolderSync::InvalidRoot) { Paths.validate_pair(@left, @left) }
    assert_raises(FolderSync::InvalidRoot) { Paths.validate_pair(@left, child) }
    assert_raises(FolderSync::InvalidRoot) { Paths.validate_pair(child, @left) }
    assert_raises(FolderSync::InvalidRoot) { Paths.validate_pair(File.join(@left, "missing"), @right) }
    validated = Paths.validate_pair(@left, @right)
    assert_instance_of Paths::ValidatedPair, validated
    assert_equal File.realpath(@left).downcase, validated.left.path.downcase
  end

  def test_reject_unc_and_non_local_roots
    assert_raises(FolderSync::Unsupported) { Paths.validate_pair("\\\\server\\share\\folder", @right) }
  end

  def test_reject_junction_alias
    alias_path = File.join(@tmp, "alias")
    Helpers.create_junction(alias_path, @left)
    assert_raises(FolderSync::InvalidRoot) { Paths.validate_pair(alias_path, @right) }
    assert_raises(FolderSync::InvalidRoot) { Paths.validate_pair(@left, alias_path) }
  ensure
    Helpers.remove_junction(alias_path) if alias_path
  end

  def test_volume_identity_change_blocks
    validated = pair
    info = Volume.for_path(validated.left.path)
    refute_empty info.identity
    assert_operator info.total_bytes, :>, 0
    assert_equal info.total_bytes, info.free_bytes + info.used_bytes
    assert_includes %w[NTFS exFAT], info.filesystem
    assert_nil validated.left.verify_identity(info.identity)
    assert_raises(FolderSync::Changed) { validated.left.verify_identity("different-volume") }
    reread = Volume.info(validated.left)
    assert_equal info.identity, reread.identity
  end

  def test_includes_empty_unicode_hidden
    Dir.mkdir(File.join(@left, "vacía_日本語"))
    File.binwrite(File.join(@left, "café.txt"), "abc")
    hidden_path = File.join(@left, "hidden.txt")
    File.binwrite(hidden_path, "")
    Helpers.hidden!(hidden_path)
    assert_operator Helpers.attributes(hidden_path) & 0x2, :>, 0, "hidden attribute must be set"

    result = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    assert_empty result.issues, result.issues.map(&:to_h).inspect
    assert_equal 3, result.entries.length
    cafe = result.entries.find { |e| e.relative_path == "café.txt" }
    refute_nil cafe
    assert_equal 3, cafe.size_bytes
    assert_equal "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", cafe.sha256
    assert result.entries.any? { |e| e.relative_path == "vacía_日本語" && e.kind == :directory }
    assert result.entries.any? { |e| e.relative_path == "hidden.txt" && e.size_bytes.zero? }
  end

  def test_spaces_unicode_and_empty_directories
    nested = File.join(@left, "carpeta con espacios", "sub ñandú")
    FileUtils.mkdir_p(nested)
    File.binwrite(File.join(@left, "carpeta con espacios", "archivo con espacios ñ.txt"), "hola")
    result = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    assert_empty result.issues
    paths = result.entries.map(&:relative_path)
    assert_includes paths, "carpeta con espacios"
    assert_includes paths, "carpeta con espacios/sub ñandú"
    file = result.entries.find { |e| e.relative_path == "carpeta con espacios/archivo con espacios ñ.txt" }
    refute_nil file
    assert_equal 4, file.size_bytes
    assert_equal "carpeta con espacios/sub ñandú", result.entries.find { |e| e.relative_path.include?("sub") }.relative_path
  end

  def test_inaccessible_is_issue
    locked = File.join(@left, "locked.txt")
    File.binwrite(locked, "abc")
    handle = Helpers.open_exclusive(locked)
    result = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    assert result.entries.none? { |e| e.relative_path == "locked.txt" }
    assert result.issues.any? { |i| i.relative_path == "locked.txt" }
  ensure
    Helpers.close_handle(handle) if handle
  end

  def test_hash_detects_equal_metadata_change
    path = File.join(@left, "same.txt")
    File.binwrite(path, "abc")
    fixed = Time.at(1_600_000_000)
    File.utime(fixed, fixed, path)
    before = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    File.binwrite(path, "xyz")
    File.utime(fixed, fixed, path)
    after = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    assert_equal before.entries[0].modified_time, after.entries[0].modified_time
    assert_equal before.entries[0].size_bytes, after.entries[0].size_bytes
    refute_equal before.entries[0].sha256, after.entries[0].sha256
  end

  def test_modified_time_preserves_ntfs_fraction
    path = File.join(@left, "fraction.txt")
    File.binwrite(path, "abc")
    time = Time.at(1_600_000_000, 750_000_000, :nsec)
    File.utime(time, time, path)
    result = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    entry = result.entries.find { |e| e.relative_path == "fraction.txt" }
    assert_equal 1_600_000_000, entry.modified_time
    assert_equal 750_000_000, entry.modified_time_subsec_nanos
  end

  def test_internal_name_collision_is_reported_without_writes
    internal = File.join(@left, ".folder-sync-lab")
    Dir.mkdir(internal)
    File.binwrite(File.join(internal, "user.txt"), "keep")
    result = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    refute_empty result.issues
    assert result.entries.none? { |e| e.relative_path.include?("user.txt") || e.relative_path.include?(".folder-sync-lab") }
    assert_equal "keep", File.binread(File.join(internal, "user.txt"))
    assert_empty Dir.children(@right)
  end

  def test_nested_junction_is_not_followed
    outside = File.join(@tmp, "outside")
    Dir.mkdir(outside)
    File.binwrite(File.join(outside, "private.txt"), "do not follow")
    jump = File.join(@left, "jump")
    Helpers.create_junction(jump, outside)

    result = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    assert_empty result.entries
    assert result.issues.any? { |i| i.relative_path == "jump" }
    assert_equal "do not follow", File.binread(File.join(outside, "private.txt"))
  ensure
    Helpers.remove_junction(jump) if jump
  end

  def test_internal_name_below_root_is_user_data
    FileUtils.mkdir_p(File.join(@left, "project", ".folder-sync-lab"))
    File.binwrite(File.join(@left, "project", ".folder-sync-lab", "user.txt"), "abc")
    result = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    assert_empty result.issues, result.issues.map(&:to_h).inspect
    assert result.entries.any? { |e| e.relative_path == "project/.folder-sync-lab/user.txt" }
    planned = FolderSync::Planner.plan(
      result, FolderSync::Snapshot.new, baseline: nil, mode: :one_way
    )
    assert_empty planned.issues
    assert planned.operations.any? do |op|
      op.relative_path == "project/.folder-sync-lab/user.txt" && op.kind == :copy_new
    end
  end

  def test_owned_internal_area_is_skipped
    internal = File.join(@left, ".folder-sync-lab")
    FileUtils.mkdir_p(File.join(internal, "versions"))
    File.binwrite(File.join(internal, "owner.json"), "folder-sync-lab")
    File.binwrite(File.join(internal, "versions", "old.bak"), "old")
    result = Scanner.scan(validated_pair_left, FolderSync::RunControl.new)
    assert_empty result.issues, result.issues.map(&:to_h).inspect
    assert_empty result.entries
  end

  def test_cancelled_scan_stops_without_writes
    File.binwrite(File.join(@left, "a.txt"), "abc")
    control = FolderSync::RunControl.new
    control.cancel
    assert_raises(FolderSync::Cancelled) do
      Scanner.scan(validated_pair_left, control)
    end
    assert_equal 1, Dir.children(@left).length
    assert_empty Dir.children(@right)
  end

  private

  def validated_pair_left
    pair.left
  end
end
