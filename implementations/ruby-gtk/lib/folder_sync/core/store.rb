# frozen_string_literal: true

require "json"
require "sqlite3"

module FolderSync
  # Local SQLite state per implementation: profiles, runs, baseline and journal.
  # Schema version 3 with application_id 1179864130, transactional migrations
  # and immediate transactions for all state changes.
  class Store
    APPLICATION_ID = 1_179_864_130
    SCHEMA_VERSION = 3
    JOURNAL_STAGE_INDEX = {
      intent: 0,
      temporary_verified: 1,
      published: 2,
      finalized: 3
    }.freeze
    INDEX_STAGE = JOURNAL_STAGE_INDEX.invert.freeze

    attr_reader :path

    def self.open(path)
      new(path)
    end

    def initialize(path)
      @path = path
      @closed = false
      @db = SQLite3::Database.new(path)
      @db.busy_timeout = 5000
      configure_schema
    rescue SQLite3::Exception => e
      close_quietly
      raise DatabaseError, "SQLite open failed: #{e.message}"
    rescue StandardError
      close_quietly
      raise
    end

    def close
      return if @closed

      @closed = true
      @db.close
      nil
    rescue SQLite3::Exception => e
      raise DatabaseError, e.message
    end

    def save_profile(profile)
      validate_profile!(profile)
      with_sqlite do
        @db.transaction(:immediate) do
          old_data = @db.get_first_value("SELECT data FROM profiles WHERE id=?", [profile.id])
          old = old_data.nil? ? nil : parse_profile(old_data)
          if old && old != profile
            pending = @db.get_first_value(
              "SELECT count(*) FROM journal j JOIN runs r ON j.run_id=r.id WHERE r.profile_id=? AND j.stage<3",
              [profile.id]
            ).to_i
            raise Changed, "Profile has pending recovery operations" unless pending.zero?

            @db.execute("DELETE FROM baseline WHERE profile_id=?", [profile.id])
            @db.execute("DELETE FROM runs WHERE profile_id=?", [profile.id])
          end
          @db.execute(
            "INSERT INTO profiles(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data",
            [profile.id, JSON.generate(profile.to_h)]
          )
        end
      end
      nil
    end

    def load_profile(id)
      with_sqlite do
        data = @db.get_first_value("SELECT data FROM profiles WHERE id=?", [id])
        next nil if data.nil?

        parse_profile(data)
      end
    end

    def begin_run(run_id, profile_id)
      raise Changed, "Run id cannot be empty" if run_id.to_s.strip.empty?

      with_sqlite do
        @db.execute(<<~SQL, [run_id, profile_id])
          INSERT INTO runs(id, profile_id)
          SELECT ?, p.id FROM profiles p
          WHERE p.id=?
            AND NOT EXISTS (
              SELECT 1 FROM journal j JOIN runs r ON r.id=j.run_id
              WHERE r.profile_id=p.id AND j.stage<3
            )
        SQL
        raise Changed, "Profile missing or has pending recovery" unless @db.changes == 1
      end
      nil
    end

    def load_baseline(profile_id)
      raise Changed, "Profile no longer exists" if load_profile(profile_id).nil?

      with_sqlite do
        rows = @db.execute(
          "SELECT relative_path, hash FROM baseline WHERE profile_id=? ORDER BY relative_path",
          [profile_id]
        )
        hashes = {}
        rows.each { |path, hash| hashes[path] = hash }
        Baseline.new(hashes: hashes)
      end
    end

    def commit_verified(run_id, entries)
      with_sqlite do
        @db.transaction(:immediate) do
          row = @db.get_first_row("SELECT profile_id FROM runs WHERE id=?", [run_id])
          raise Changed, "Unknown or invalidated run" if row.nil?

          profile_id = row[0]
          blocked = @db.get_first_value(<<~SQL, [profile_id, profile_id, run_id]).to_i
            SELECT EXISTS(
              SELECT 1 FROM journal j JOIN runs r ON r.id=j.run_id
              WHERE r.profile_id=? AND j.stage<3
            ) OR EXISTS(
              SELECT 1 FROM runs newer
              WHERE newer.profile_id=? AND newer.rowid > (SELECT rowid FROM runs WHERE id=?)
            )
          SQL
          raise Changed, "Run is stale or recovery is pending" unless blocked.zero?

          entries.each do |entry|
            @db.execute(<<~SQL, [profile_id, entry.relative_path, entry.hash])
              INSERT INTO baseline(profile_id,relative_path,hash) VALUES(?,?,?)
              ON CONFLICT(profile_id,relative_path) DO UPDATE SET hash=excluded.hash
            SQL
          end
        end
      end
      nil
    end

    def record_intent(intent)
      valid = intent.is_a?(JournalIntent) &&
              !intent.operation_id.to_s.strip.empty? &&
              !intent.run_id.to_s.strip.empty? &&
              intent.stage == :intent &&
              Planner.valid_path?(intent.relative_path) &&
              Planner.valid_temporary_path?(intent.temporary_path) &&
              intent.relative_path.downcase != intent.temporary_path.downcase &&
              FolderSync.valid_sha256?(intent.expected_sha256)
      raise Changed, "Invalid journal intent" unless valid

      with_sqlite do
        @db.execute(<<~SQL, [intent.operation_id, JSON.generate(intent.to_h), intent.run_id])
          INSERT INTO journal(operation_id, run_id, data, stage)
          SELECT ?, r.id, ?, 0 FROM runs r
          WHERE r.id=?
            AND r.rowid = (SELECT MAX(newer.rowid) FROM runs newer WHERE newer.profile_id=r.profile_id)
            AND NOT EXISTS (
              SELECT 1 FROM journal j JOIN runs previous ON previous.id=j.run_id
              WHERE previous.profile_id=r.profile_id AND j.stage<3
            )
        SQL
        raise Changed, "Run missing or profile has pending recovery" unless @db.changes == 1
      end
      nil
    end

    def advance_intent(id, from, to)
      from = from.to_sym
      to = to.to_sym
      from_index = JOURNAL_STAGE_INDEX[from]
      to_index = JOURNAL_STAGE_INDEX[to]
      unless from_index && to_index && to_index == from_index + 1 && to != :finalized
        raise Changed, "Invalid journal transition"
      end

      with_sqlite do
        @db.execute(
          "UPDATE journal SET stage=? WHERE operation_id=? AND stage=?",
          [to_index, id, from_index]
        )
        raise Changed, "Journal state changed or operation not found" unless @db.changes == 1
      end
      nil
    end

    def pending_intents(profile_id)
      with_sqlite do
        rows = @db.execute(<<~SQL, [profile_id])
          SELECT j.data, j.stage FROM journal j
          JOIN runs r ON j.run_id=r.id
          WHERE r.profile_id=? AND j.stage<3
          ORDER BY j.operation_id
        SQL
        rows.map do |data, stage|
          intent = parse_intent(data)
          mapped = INDEX_STAGE[stage.to_i]
          raise Changed, "Invalid journal state" if mapped.nil? || mapped == :finalized

          intent.stage = mapped
          intent
        end
      end
    end

    def finalize_intent(id, verified)
      with_sqlite do
        @db.transaction(:immediate) do
          row = @db.get_first_row(<<~SQL, [id])
            SELECT j.data, r.profile_id FROM journal j
            JOIN runs r ON r.id=j.run_id
            WHERE j.operation_id=? AND j.stage=2
          SQL
          raise Changed, "Operation is not published" if row.nil?

          intent = parse_intent(row[0])
          profile_id = row[1]
          if verified.relative_path != intent.relative_path ||
             verified.hash != intent.expected_sha256
            raise Changed, "Verified result does not match intent"
          end

          @db.execute(<<~SQL, [profile_id, verified.relative_path, verified.hash])
            INSERT INTO baseline(profile_id,relative_path,hash) VALUES(?,?,?)
            ON CONFLICT(profile_id,relative_path) DO UPDATE SET hash=excluded.hash
          SQL
          @db.execute(
            "UPDATE journal SET stage=3 WHERE operation_id=? AND stage=2",
            [id]
          )
          raise Changed, "Journal state changed or operation not found" unless @db.changes == 1
        end
      end
      nil
    end

    # Remove an intent only while publication has not happened and the caller
    # has already removed its exclusive temporary. Crashes never reach here.
    def discard_intent(id)
      with_sqlite do
        @db.execute("DELETE FROM journal WHERE operation_id=? AND stage IN (0,1)", [id])
        raise Changed, "Journal state changed or operation not found" unless @db.changes == 1
      end
      nil
    end

    private

    def configure_schema
      application = @db.get_first_value("PRAGMA application_id").to_i
      version = @db.get_first_value("PRAGMA user_version").to_i
      tables = @db.get_first_value(
        "SELECT count(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'"
      ).to_i
      fresh = application.zero? && version.zero? && tables.zero?
      unless fresh
        if application != APPLICATION_ID || version < 1 || version > SCHEMA_VERSION
          raise Unsupported, "Unknown database owner or unsupported schema version"
        end
      end

      @db.execute("PRAGMA foreign_keys = ON")
      @db.transaction(:immediate) do
        if version.zero?
          @db.execute_batch(
            "CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL, data TEXT NOT NULL);"
          )
        end
        if version < 2
          @db.execute_batch(<<~SQL)
            CREATE TABLE runs(id TEXT PRIMARY KEY NOT NULL, profile_id TEXT NOT NULL REFERENCES profiles(id));
            CREATE TABLE baseline(profile_id TEXT NOT NULL REFERENCES profiles(id), relative_path TEXT NOT NULL, hash TEXT, PRIMARY KEY(profile_id, relative_path));
          SQL
        end
        if version < 3
          @db.execute_batch(<<~SQL)
            CREATE TABLE journal(operation_id TEXT PRIMARY KEY NOT NULL, run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE, data TEXT NOT NULL, stage INTEGER NOT NULL CHECK(stage BETWEEN 0 AND 3));
            CREATE INDEX journal_run_idx ON journal(run_id);
          SQL
        end
        @db.execute("PRAGMA application_id = #{APPLICATION_ID}")
        @db.execute("PRAGMA user_version = #{SCHEMA_VERSION}")
      end
      @db.execute("PRAGMA journal_mode = WAL")
      @db.execute("PRAGMA synchronous = FULL")
    end

    def validate_profile!(profile)
      absolute = ->(path) { path.is_a?(String) && path.match?(/\A[A-Za-z]:[\\\/]/) }
      valid = profile.id.to_s.strip != "" &&
              profile.left_volume.to_s != "" &&
              profile.right_volume.to_s != "" &&
              absolute.call(profile.left_path) &&
              absolute.call(profile.right_path)
      return if valid

      raise InvalidRoot, "Profile needs an id, absolute paths and volume identities"
    end

    def parse_profile(data)
      Profile.from_h(JSON.parse(data))
    rescue JSON::ParserError, SerializationError => e
      raise SerializationError, "Invalid stored profile: #{e.message}"
    end

    def parse_intent(data)
      JournalIntent.from_h(JSON.parse(data))
    rescue JSON::ParserError, SerializationError => e
      raise SerializationError, "Invalid stored journal intent: #{e.message}"
    end

    def with_sqlite
      yield
    rescue SQLite3::Exception => e
      raise DatabaseError, e.message
    end

    def close_quietly
      return if @db.nil? || @closed

      @closed = true
      @db.close
    rescue StandardError
      nil
    end
  end
end
