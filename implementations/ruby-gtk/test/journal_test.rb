# frozen_string_literal: true

require_relative "test_helper"
require "sqlite3"

class JournalTest < Minitest::Test
  HASH = "a" * 64
  TEMP = "data/.fsl-tmp-1234-0123456789abcdef"

  def setup
    @dir = Dir.mktmpdir("fsl-journal")
    @stores = []
    @db = File.join(@dir, "app.db")
    @store = open_store
    @profile = FolderSync::Profile.new(
      id: "p", left_path: "C:\\a", right_path: "D:\\b",
      left_volume: "vol-a", right_volume: "vol-b"
    )
    @store.save_profile(@profile)
    @store.begin_run("run", "p")
  end

  def teardown
    @stores.each do |store|
      store.close
    rescue StandardError
      nil
    end
    FileUtils.remove_entry(@dir) if @dir && Dir.exist?(@dir)
  end

  def open_store(path = @db)
    store = FolderSync::Store.open(path)
    @stores << store
    store
  end

  def intent(overrides = {})
    defaults = {
      operation_id: "op-1",
      run_id: "run",
      relative_path: "data/file.txt",
      temporary_path: TEMP,
      expected_sha256: HASH,
      stage: :intent
    }
    FolderSync::JournalIntent.new(**defaults.merge(overrides))
  end

  def sqlite_connection
    db = SQLite3::Database.new(@db)
    db.busy_timeout = 5000
    db
  end

  def test_migration_from_schema_v2_retains_profile_and_existing_run
    path = File.join(@dir, "v2.db")
    db = SQLite3::Database.new(path)
    db.execute_batch(
      "PRAGMA application_id=1179864130; PRAGMA user_version=2;" \
      "CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL,data TEXT NOT NULL);" \
      "CREATE TABLE runs(id TEXT PRIMARY KEY NOT NULL, profile_id TEXT NOT NULL REFERENCES profiles(id));" \
      "CREATE TABLE baseline(profile_id TEXT NOT NULL REFERENCES profiles(id), relative_path TEXT NOT NULL, hash TEXT, PRIMARY KEY(profile_id,relative_path));"
    )
    db.execute("INSERT INTO profiles VALUES(?, ?)", ["p", JSON.generate(@profile.to_h)])
    db.execute("INSERT INTO runs VALUES('run', 'p')")
    db.close

    store = open_store(path)
    assert_equal @profile, store.load_profile("p")
    store.record_intent(intent)
    assert_equal [intent], store.pending_intents("p")
    check = SQLite3::Database.new(path)
    assert_equal 3, check.get_first_value("PRAGMA user_version")
    check.close
  end

  def test_intent_survives_restart_before_any_write
    @store.record_intent(intent)
    @store.close
    reopened = open_store
    assert_equal [intent], reopened.pending_intents("p")
  end

  def test_stage_transitions_are_ordered_and_durable
    @store.record_intent(intent)
    assert_raises(FolderSync::Changed) do
      @store.advance_intent("op-1", :intent, :published)
    end
    @store.advance_intent("op-1", :intent, :temporary_verified)
    assert_raises(FolderSync::Changed) do
      @store.advance_intent("op-1", :intent, :temporary_verified)
    end
    @store.close
    reopened = open_store
    assert_equal :temporary_verified, reopened.pending_intents("p")[0].stage
    reopened.advance_intent("op-1", :temporary_verified, :published)
    assert_raises(FolderSync::Changed) do
      reopened.advance_intent("op-1", :published, :finalized)
    end
    assert_equal :published, reopened.pending_intents("p")[0].stage

    wrong = FolderSync::VerifiedEntry.matching("data/other.txt", HASH, HASH)
    assert_raises(FolderSync::Changed) { reopened.finalize_intent("op-1", wrong) }
    assert_equal :published, reopened.pending_intents("p")[0].stage

    verified = FolderSync::VerifiedEntry.matching("data/file.txt", HASH, HASH)
    reopened.finalize_intent("op-1", verified)
    assert_empty reopened.pending_intents("p")
    assert_equal HASH, reopened.load_baseline("p").hashes["data/file.txt"]
  end

  def test_profile_cannot_change_while_recovery_is_pending
    @store.record_intent(intent)
    changed = @profile
    changed.right_volume = "other"
    assert_raises(FolderSync::Changed) { @store.save_profile(changed) }
    assert_equal "vol-b", @store.load_profile("p").right_volume
    assert_equal [intent], @store.pending_intents("p")
  end

  def test_only_one_pending_intent_per_profile_prevents_overlap
    @store.record_intent(intent)
    assert_raises(FolderSync::Changed) { @store.begin_run("run-2", "p") }
    second = intent(operation_id: "op-2")
    assert_raises(FolderSync::Changed) { @store.record_intent(second) }
    assert_equal [intent], @store.pending_intents("p")
  end

  def test_pending_and_stale_runs_cannot_change_baseline
    verified = FolderSync::VerifiedEntry.matching("data/file.txt", HASH, HASH)
    @store.record_intent(intent)
    assert_raises(FolderSync::Changed) { @store.commit_verified("run", [verified]) }
    assert_empty @store.load_baseline("p").hashes
  end

  def test_stale_run_cannot_change_baseline_even_without_pending_journal
    @store.begin_run("newer", "p")
    verified = FolderSync::VerifiedEntry.matching("data/file.txt", HASH, HASH)
    assert_raises(FolderSync::Changed) { @store.commit_verified("run", [verified]) }
    assert_empty @store.load_baseline("p").hashes
  end

  def test_stale_run_cannot_start_journal_operation
    @store.begin_run("newer", "p")
    assert_raises(FolderSync::Changed) { @store.record_intent(intent) }
    assert_empty @store.pending_intents("p")
  end

  def test_failed_finalization_keeps_pending_record_and_old_baseline
    @store.record_intent(intent)
    @store.advance_intent("op-1", :intent, :temporary_verified)
    @store.advance_intent("op-1", :temporary_verified, :published)
    other = sqlite_connection
    other.execute_batch(<<~SQL)
      CREATE TRIGGER fail_baseline BEFORE INSERT ON baseline
      BEGIN SELECT RAISE(ABORT, 'injected'); END;
    SQL
    other.close
    verified = FolderSync::VerifiedEntry.matching("data/file.txt", HASH, HASH)
    assert_raises(FolderSync::DatabaseError) { @store.finalize_intent("op-1", verified) }
    assert_empty @store.load_baseline("p").hashes
    assert_equal :published, @store.pending_intents("p")[0].stage
  end

  def test_invalid_or_duplicate_intents_are_rejected
    invalid = [
      intent(relative_path: "../outside"),
      intent(temporary_path: ".folder-sync-lab/nested/tmp-1"),
      intent(temporary_path: "other/.temp-123"),
      intent(temporary_path: ".folder-sync-lab/"),
      intent(temporary_path: "data/.fsl-tmp-1234-0123456789abcdef", relative_path: "data/.fsl-tmp-1234-0123456789abcdef"),
      intent(expected_sha256: "invalid"),
      intent(stage: :published),
      intent(operation_id: "  "),
      intent(run_id: ""),
      intent(relative_path: "data/file.txt", temporary_path: "data/.fsl-tmp-1234-0123456789abcdeZ")
    ]
    invalid.each do |candidate|
      assert_raises(FolderSync::Changed, "accepted invalid intent: #{candidate.to_h}") do
        @store.record_intent(candidate)
      end
    end
    @store.record_intent(intent)
    assert_raises(FolderSync::Changed) { @store.record_intent(intent) }
    assert_equal [intent], @store.pending_intents("p")
  end

  def test_discard_intent_allows_retry_only_before_publish
    @store.record_intent(intent)
    @store.advance_intent("op-1", :intent, :temporary_verified)
    @store.discard_intent("op-1")
    assert_empty @store.pending_intents("p")
    @store.begin_run("run-2", "p")

    second = intent(operation_id: "op-2", run_id: "run-2")
    @store.record_intent(second)
    @store.advance_intent("op-2", :intent, :temporary_verified)
    @store.advance_intent("op-2", :temporary_verified, :published)
    assert_raises(FolderSync::Changed) { @store.discard_intent("op-2") }
    assert_equal [:published], @store.pending_intents("p").map(&:stage)
  end
end
