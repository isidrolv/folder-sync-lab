# frozen_string_literal: true

require_relative "test_helper"
require "sqlite3"

class StoreTest < Minitest::Test
  A = "a" * 64
  B = "b" * 64

  def setup
    @dir = Dir.mktmpdir("fsl-store")
    @stores = []
  end

  def teardown
    @stores.each do |store|
      store.close
    rescue StandardError
      nil
    end
    FileUtils.remove_entry(@dir) if @dir && Dir.exist?(@dir)
  end

  def open_store(path = File.join(@dir, "state.db"))
    store = FolderSync::Store.open(path)
    @stores << store
    store
  end

  def profile
    FolderSync::Profile.new(
      id: "profile-1",
      left_path: "C:\\left",
      right_path: "D:\\right",
      left_volume: "volume-a",
      right_volume: "volume-b"
    )
  end

  def test_profile_roundtrip
    db = File.join(@dir, "state.db")
    store = open_store(db)
    store.save_profile(profile)
    store.close
    reopened = open_store(db)
    loaded = reopened.load_profile("profile-1")
    refute_nil loaded
    assert_equal profile, loaded
    assert_equal :one_way, loaded.mode
    assert_nil reopened.load_profile("missing")
  end

  def test_new_profile_defaults_one_way
    parsed = FolderSync::Profile.from_h(
      "id" => "p", "left_path" => "C:\\l", "right_path" => "D:\\r",
      "left_volume" => "v1", "right_volume" => "v2"
    )
    assert_equal :one_way, parsed.mode
    store = open_store
    store.save_profile(parsed)
    assert_equal :one_way, store.load_profile("p").mode
  end

  def test_profile_requires_absolute_paths_and_volumes
    store = open_store
    bad = FolderSync::Profile.new(
      id: "p", left_path: "relative", right_path: "D:\\right",
      left_volume: "v1", right_volume: "v2"
    )
    assert_raises(FolderSync::InvalidRoot) { store.save_profile(bad) }
    empty_id = FolderSync::Profile.new(
      id: "  ", left_path: "C:\\left", right_path: "D:\\right",
      left_volume: "v1", right_volume: "v2"
    )
    assert_raises(FolderSync::InvalidRoot) { store.save_profile(empty_id) }
  end

  def test_failed_entry_never_updates_baseline
    store = open_store
    store.save_profile(profile)
    store.begin_run("run-1", "profile-1")
    assert_raises(FolderSync::Changed) do
      FolderSync::VerifiedEntry.matching("x.txt", A, B)
    end
    assert_empty store.load_baseline("profile-1").hashes
  end

  def test_commit_verified_is_scoped_to_run_profile
    store = open_store
    store.save_profile(profile)
    store.begin_run("run-1", "profile-1")
    entry = FolderSync::VerifiedEntry.matching("x.txt", A, A)
    assert_raises(FolderSync::Changed) { store.commit_verified("unknown-run", [entry]) }
    store.commit_verified("run-1", [entry])
    assert_equal A, store.load_baseline("profile-1").hashes["x.txt"]
    assert_raises(FolderSync::Changed) { store.load_baseline("missing-profile") }
  end

  def test_schema_upgrade_preserves_profile
    db = File.join(@dir, "state.db")
    connection = SQLite3::Database.new(db)
    connection.execute_batch(
      "PRAGMA application_id = 1179864130; PRAGMA user_version = 1;" \
      "CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL, data TEXT NOT NULL);"
    )
    connection.execute(
      "INSERT INTO profiles(id, data) VALUES(?, ?)",
      ["profile-1", JSON.generate(profile.to_h)]
    )
    connection.close

    store = open_store(db)
    assert_equal profile, store.load_profile("profile-1")
    assert_empty store.load_baseline("profile-1").hashes

    check = SQLite3::Database.new(db)
    assert_equal 3, check.get_first_value("PRAGMA user_version")
    assert_equal 1_179_864_130, check.get_first_value("PRAGMA application_id")
    check.close
  end

  def test_two_stores_do_not_share_mutable_database
    first = open_store(File.join(@dir, "first.db"))
    second = open_store(File.join(@dir, "second.db"))
    first.save_profile(profile)
    assert_nil second.load_profile("profile-1")
  end

  def test_transaction_failure_rolls_back_all_entries
    db = File.join(@dir, "state.db")
    store = open_store(db)
    store.save_profile(profile)
    store.begin_run("run-1", "profile-1")
    other = SQLite3::Database.new(db)
    other.execute_batch(<<~SQL)
      CREATE TRIGGER simulated_disk_failure BEFORE INSERT ON baseline
      WHEN NEW.relative_path='fail.txt'
      BEGIN SELECT RAISE(ABORT, 'injected failure'); END;
    SQL
    other.close

    entries = [
      FolderSync::VerifiedEntry.matching("first.txt", A, A),
      FolderSync::VerifiedEntry.matching("fail.txt", B, B)
    ]
    assert_raises(FolderSync::DatabaseError) { store.commit_verified("run-1", entries) }
    assert_empty store.load_baseline("profile-1").hashes
  end

  def test_profile_change_invalidates_old_run_and_baseline
    store = open_store
    changed = profile
    store.save_profile(changed)
    store.begin_run("run-1", "profile-1")
    store.commit_verified("run-1", [FolderSync::VerifiedEntry.matching("x.txt", A, A)])
    changed.right_volume = "new-device"
    store.save_profile(changed)
    assert_empty store.load_baseline("profile-1").hashes
    assert_raises(FolderSync::Changed) do
      store.commit_verified("run-1", [FolderSync::VerifiedEntry.matching("x.txt", A, A)])
    end
  end

  def test_future_or_foreign_schema_is_not_adopted
    foreign = File.join(@dir, "foreign.db")
    connection = SQLite3::Database.new(foreign)
    connection.execute_batch("CREATE TABLE user_data(value TEXT);")
    connection.close
    assert_raises(FolderSync::Unsupported) { FolderSync::Store.open(foreign) }

    future = File.join(@dir, "future.db")
    connection = SQLite3::Database.new(future)
    connection.execute_batch("PRAGMA application_id = 1179864130; PRAGMA user_version = 999;")
    connection.close
    assert_raises(FolderSync::Unsupported) { FolderSync::Store.open(future) }
  end

  def test_unverified_or_unsafe_entry_is_rejected
    ["../escape", "C:/absolute", "NUL.txt", ".folder-sync-lab/x"].each do |path|
      assert_raises(FolderSync::Changed) do
        FolderSync::VerifiedEntry.matching(path, A, A)
      end
    end
    assert_raises(FolderSync::Changed) do
      FolderSync::VerifiedEntry.matching("x.txt", "not a hash", "not a hash")
    end
    assert_raises(FolderSync::Changed) do
      FolderSync::VerifiedEntry.matching("x.txt", "A" * 64, "A" * 64)
    end
  end

  def test_verified_absence_is_saved_without_file_operations
    store = open_store
    store.save_profile(profile)
    store.begin_run("run-1", "profile-1")
    store.commit_verified("run-1", [FolderSync::VerifiedEntry.matching("gone.txt", nil, nil)])
    baseline = store.load_baseline("profile-1")
    assert baseline.hashes.key?("gone.txt")
    assert_nil baseline.hashes["gone.txt"]
  end

  def test_begin_run_requires_existing_profile_and_unique_id
    store = open_store
    assert_raises(FolderSync::Changed) { store.begin_run("run-1", "missing") }
    store.save_profile(profile)
    store.begin_run("run-1", "profile-1")
    assert_raises(FolderSync::DatabaseError) { store.begin_run("run-1", "profile-1") }
    assert_raises(FolderSync::Changed) { store.begin_run("  ", "profile-1") }
  end
end
