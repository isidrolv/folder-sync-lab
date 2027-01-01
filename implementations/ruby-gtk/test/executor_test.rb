# frozen_string_literal: true

require_relative "test_helper"
require_relative "support/win32_helpers"

class ExecutorTest < Minitest::Test
  Helpers = TestSupport::Win32Helpers
  EMPTY_SHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

  def setup
    @dir = Dir.mktmpdir("fsl-exec")
    @left = File.join(@dir, "origen")
    @right = File.join(@dir, "destino")
    Dir.mkdir(@left)
    Dir.mkdir(@right)
    @store = FolderSync::Store.open(File.join(@dir, "app.db"))
    @profile = FolderSync::Profile.new(
      id: "p",
      left_path: @left,
      right_path: @right,
      left_volume: FolderSync::Windows::Volume.for_path(@left).identity,
      right_volume: FolderSync::Windows::Volume.for_path(@right).identity
    )
    @store.save_profile(@profile)
    @run_counter = 0
  end

  def teardown
    @store.close
  rescue StandardError
    nil
  ensure
    FileUtils.remove_entry(@dir) if @dir && Dir.exist?(@dir)
  end

  def next_run_id
    @run_counter += 1
    "run-#{@run_counter}"
  end

  def analyze
    pair = FolderSync::Windows::Paths.validate_pair(@left, @right)
    control = FolderSync::RunControl.new
    left_snapshot = FolderSync::Windows::Scanner.scan(pair.left, control)
    right_snapshot = FolderSync::Windows::Scanner.scan(pair.right, control)
    plan = FolderSync::Planner.plan(left_snapshot, right_snapshot, baseline: nil, mode: :one_way)
    {
      plan: plan,
      left_snapshot: left_snapshot,
      right_snapshot: right_snapshot,
      pair: pair
    }
  end

  def execution_for(preview, run_id: next_run_id, control: FolderSync::RunControl.new,
                    source_snapshot: preview[:left_snapshot],
                    destination_snapshot: preview[:right_snapshot],
                    plan: preview[:plan])
    @store.begin_run(run_id, @profile.id)
    FolderSync::Execution.new(
      plan: plan,
      store: @store,
      run_id: run_id,
      profile_id: @profile.id,
      left: @left,
      right: @right,
      control: control,
      source_snapshot: source_snapshot,
      destination_snapshot: destination_snapshot
    )
  end

  def execute(preview, emit: nil, **options)
    execution = execution_for(preview, **options)
    FolderSync::Executor.execute(execution, &(emit || proc {}))
  end

  def versions_dir
    File.join(@right, ".folder-sync-lab", "versions")
  end

  def version_files_for(name)
    root = versions_dir
    return [] unless Dir.exist?(root)

    Dir.glob(File.join(root, "**", "*")).select { |path| File.file?(path) && File.basename(path).start_with?("#{name}.") }
  end

  def temp_files_in_right
    Dir.glob(File.join(@right, "**", ".fsl-tmp-*"), File::FNM_DOTMATCH)
  end

  def test_copies_new_file_and_verifies_destination
    File.binwrite(File.join(@left, "hola.txt"), "abc")
    preview = analyze
    events = []
    summary = execute(preview, emit: ->(event) { events << event })

    assert_equal 1, summary.completed.length
    assert_empty summary.failed
    assert_equal 3, summary.copied_bytes
    refute summary.cancelled
    assert_equal "abc", File.binread(File.join(@right, "hola.txt"))
    assert events.any? { |e| e.phase == "copying" }
    assert events.any? { |e| e.phase == "verifying" }
    assert events.any? { |e| e.phase == "completed" && e.bytes_total == 3 }
    assert File.exist?(File.join(@right, ".folder-sync-lab", "owner.json"))
    assert_equal "folder-sync-lab", File.read(File.join(@right, ".folder-sync-lab", "owner.json")).strip
    assert Dir.exist?(versions_dir)
    assert_empty temp_files_in_right
    digest = Digest::SHA256.hexdigest("abc")
    assert_equal digest, @store.load_baseline("p").hashes["hola.txt"]
  end

  def test_create_directories_unicode_and_spaces
    nested = File.join(@left, "vacía", "con espacios ñ")
    FileUtils.mkdir_p(nested)
    Dir.mkdir(File.join(@left, "vacía", "empty"))
    File.binwrite(File.join(nested, "archivo.txt"), "hola")

    preview = analyze
    summary = execute(preview)

    assert_empty summary.failed
    assert_equal 4, summary.copied_bytes
    assert_equal "hola", File.binread(File.join(@right, "vacía", "con espacios ñ", "archivo.txt"))
    assert Dir.exist?(File.join(@right, "vacía", "empty"))
    assert summary.completed.any? { |o| o.relative_path == "vacía/empty" && o.status == :completed }
    assert_equal 4, summary.completed.length
    assert_equal 3, summary.completed.count { |o| o.relative_path != "vacía/con espacios ñ/archivo.txt" }
  end

  def test_replace_keeps_previous_version
    File.binwrite(File.join(@left, "doc.txt"), "nuevo")
    File.binwrite(File.join(@right, "doc.txt"), "anterior")
    preview = analyze
    assert_equal :replace, preview[:plan].operations.find { |op| op.relative_path == "doc.txt" }.kind
    summary = execute(preview)

    assert_equal 1, summary.completed.length
    assert_empty summary.failed
    assert_equal "nuevo", File.binread(File.join(@right, "doc.txt"))
    kept = version_files_for("doc.txt")
    assert_equal 1, kept.length
    assert_equal "anterior", File.binread(kept.first)
    assert_match(/doc\.txt\.\d+\.bak\z/, File.basename(kept.first))
    assert_equal Digest::SHA256.hexdigest("nuevo"), @store.load_baseline("p").hashes["doc.txt"]
    assert @store.load_baseline("p").hashes.key?("doc.txt")
  end

  def test_destination_only_files_are_never_deleted
    File.binwrite(File.join(@left, "a.txt"), "a")
    File.binwrite(File.join(@right, "solo-destino.txt"), "conservar")
    preview = analyze
    summary = execute(preview)

    assert_equal 1, summary.copied_bytes
    assert_equal "conservar", File.binread(File.join(@right, "solo-destino.txt"))
    assert_equal "a", File.binread(File.join(@right, "a.txt"))
    skipped_paths = summary.skipped.map(&:relative_path)
    assert_includes skipped_paths, "solo-destino.txt"
  end

  def test_changed_source_keeps_destination_untouched_on_new_file
    source = File.join(@left, "x.txt")
    File.binwrite(source, "abc")
    preview = analyze
    File.binwrite(source, "cambiado")
    summary = execute(preview)

    assert_equal 1, summary.failed.length
    assert_empty summary.completed
    refute File.exist?(File.join(@right, "x.txt"))
    assert_empty temp_files_in_right
    assert_empty @store.pending_intents("p")
    assert_empty version_files_for("x.txt")
  end

  def test_changed_source_same_size_after_analysis_keeps_destination_untouched
    source = File.join(@left, "x.txt")
    destination = File.join(@right, "x.txt")
    File.binwrite(source, "abc")
    File.binwrite(destination, "old!")
    preview = analyze
    File.binwrite(source, "xyz")
    summary = execute(preview, source_snapshot: preview[:left_snapshot])

    assert_equal 1, summary.failed.length
    assert_equal "old!", File.binread(destination)
    assert_empty version_files_for("x.txt")
    assert_empty @store.pending_intents("p")
    assert_empty temp_files_in_right
  end

  def test_destination_changed_since_analysis_blocks_replace
    File.binwrite(File.join(@left, "x.txt"), "nuevo")
    destination = File.join(@right, "x.txt")
    File.binwrite(destination, "viejo")
    preview = analyze
    File.binwrite(destination, "otro!")
    summary = execute(preview, destination_snapshot: preview[:right_snapshot])

    assert_equal 1, summary.failed.length
    assert_equal "otro!", File.binread(destination)
    assert_empty version_files_for("x.txt")
    assert_empty @store.pending_intents("p")
    assert_empty temp_files_in_right
  end

  def test_destination_appearing_after_analysis_blocks_copy_new
    File.binwrite(File.join(@left, "new.txt"), "origen")
    preview = analyze
    destination = File.join(@right, "new.txt")
    File.binwrite(destination, "intruso")
    summary = execute(preview, destination_snapshot: preview[:right_snapshot])

    assert_equal 1, summary.failed.length
    assert_equal "intruso", File.binread(destination)
    assert_empty temp_files_in_right
    assert_empty @store.pending_intents("p")
  end

  def test_cancellation_keeps_already_published_files
    File.binwrite(File.join(@left, "1.txt"), "1")
    File.binwrite(File.join(@left, "2.txt"), "2")
    preview = analyze
    control = FolderSync::RunControl.new
    summary = execute(preview, control: control, emit: lambda { |event|
      control.cancel if event.phase == "completed"
    })

    assert summary.cancelled
    assert_equal 1, summary.completed.length
    assert_equal "1", File.binread(File.join(@right, "1.txt"))
    refute File.exist?(File.join(@right, "2.txt"))
    assert_empty temp_files_in_right
    assert_empty @store.pending_intents("p")
  end

  def test_cancellation_between_blocks_discards_temporary_and_keeps_destination_untouched
    payload = (0...(2 * 1024 * 1024)).map { |i| (i % 251).chr }.join.b
    File.binwrite(File.join(@left, "big.bin"), payload)
    preview = analyze
    control = FolderSync::RunControl.new
    summary = execute(preview, control: control, emit: lambda { |event|
      control.cancel if event.phase == "copying"
    })

    assert summary.cancelled
    assert_empty summary.completed
    refute File.exist?(File.join(@right, "big.bin"))
    assert_empty temp_files_in_right
    assert_empty @store.pending_intents("p")
  end

  def test_pause_blocks_publication_until_resume
    File.binwrite(File.join(@left, "a.txt"), "abc")
    preview = analyze
    control = FolderSync::RunControl.new
    control.pause
    observed_published = nil
    resumer = Thread.new do
      sleep 0.15
      observed_published = File.exist?(File.join(@right, "a.txt"))
      control.resume
    end
    summary = execute(preview, control: control)
    resumer.join

    assert_equal false, observed_published, "paused execution must not publish"
    assert_equal 1, summary.completed.length
    assert_equal "abc", File.binread(File.join(@right, "a.txt"))
  end

  def test_plan_with_issues_copies_nothing
    File.binwrite(File.join(@left, "a.txt"), "a")
    broken = FolderSync::SyncPlan.new(
      operations: [],
      issues: [FolderSync::Issue.new(relative_path: nil, reason: "test")],
      transfer_bytes: 0
    )
    preview = analyze
    error = assert_raises(FolderSync::Changed) do
      execute(preview, plan: broken)
    end
    assert_match(/Plan contains issues/, error.message)
    refute File.exist?(File.join(@right, "a.txt"))
    refute File.exist?(File.join(@right, ".folder-sync-lab"))
  end

  def test_internal_folder_without_marker_blocks_execution
    File.binwrite(File.join(@left, "a.txt"), "a")
    preview = analyze
    internal = File.join(@right, ".folder-sync-lab")
    Dir.mkdir(internal)
    File.binwrite(File.join(internal, "user.txt"), "ajeno")
    assert_raises(FolderSync::InvalidRoot) { execute(preview) }
    refute File.exist?(File.join(@right, "a.txt"))
    assert_equal "ajeno", File.binread(File.join(internal, "user.txt"))
    refute File.exist?(File.join(internal, "owner.json"))
  end

  def test_internal_folder_with_foreign_marker_blocks_execution
    File.binwrite(File.join(@left, "a.txt"), "a")
    preview = analyze
    internal = File.join(@right, ".folder-sync-lab")
    Dir.mkdir(internal)
    File.binwrite(File.join(internal, "owner.json"), "otra-aplicacion")
    assert_raises(FolderSync::InvalidRoot) { execute(preview) }
    refute File.exist?(File.join(@right, "a.txt"))
    assert_equal "otra-aplicacion", File.read(File.join(internal, "owner.json"))
  end

  def test_second_run_reports_no_changes
    File.binwrite(File.join(@left, "a.txt"), "a")
    first_preview = analyze
    first = execute(first_preview)
    assert_equal 1, first.completed.length

    second_preview = analyze
    assert_equal 0, second_preview[:plan].transfer_bytes
    assert_equal 1, second_preview[:plan].operations.length
    assert_equal :unchanged, second_preview[:plan].operations[0].kind
    second = execute(second_preview)

    assert_equal 0, second.copied_bytes
    assert_empty second.completed
    assert_empty second.failed
    assert_equal ["a.txt"], second.skipped.map(&:relative_path)
    assert_equal "a", File.binread(File.join(@right, "a.txt"))
  end

  def test_zero_bytes_file_completes_without_division
    File.binwrite(File.join(@left, "empty.txt"), "")
    preview = analyze
    assert_equal :copy_new, preview[:plan].operations[0].kind
    assert_equal 0, preview[:plan].operations[0].bytes
    events = []
    summary = execute(preview, emit: ->(event) { events << event })

    assert_equal 1, summary.completed.length
    assert_equal 0, summary.copied_bytes
    assert_equal 0, summary.completed[0].bytes
    assert_equal 0, File.size(File.join(@right, "empty.txt"))
    assert_equal EMPTY_SHA256, Digest::SHA256.file(File.join(@right, "empty.txt")).hexdigest
    assert events.any? { |e| e.phase == "completed" && e.bytes_total == 0 && e.bytes_done == 0 }
    assert_equal EMPTY_SHA256, @store.load_baseline("p").hashes["empty.txt"]
  end

  def test_copy_larger_than_buffer_and_verifies_hash
    size = (2.5 * 1024 * 1024).to_i
    payload = (0...size).map { |i| (i % 251).chr }.join.b
    source = File.join(@left, "big.bin")
    File.binwrite(source, payload)
    preview = analyze
    events = []
    summary = execute(preview, emit: ->(event) { events << event })

    assert_equal size, summary.copied_bytes
    assert_equal 1, summary.completed.length
    destination = File.join(@right, "big.bin")
    assert_equal size, File.size(destination)
    assert_equal Digest::SHA256.file(source).hexdigest, Digest::SHA256.file(destination).hexdigest
    assert events.any? { |e| e.phase == "copying" && e.bytes_done.positive? }
    assert_operator events.count { |e| e.phase == "copying" }, :>=, 2
  end

  def test_locked_source_fails_without_publishing_or_leaving_pending_intent
    source = File.join(@left, "locked.txt")
    File.binwrite(source, "abc")
    preview = analyze
    handle = Helpers.open_exclusive(source)
    summary = execute(preview)

    assert_equal 1, summary.failed.length
    refute File.exist?(File.join(@right, "locked.txt"))
    assert_empty temp_files_in_right
    assert_empty @store.pending_intents("p")
  ensure
    Helpers.close_handle(handle) if handle
  end

  def test_preserves_modification_time
    source = File.join(@left, "time.txt")
    File.binwrite(source, "abc")
    time = Time.at(1_600_000_000, 750_000_000, :nsec)
    File.utime(time, time, source)
    preview = analyze
    summary = execute(preview)

    assert_empty summary.failed
    destination = File.join(@right, "time.txt")
    stat = File.lstat(destination)
    assert_equal 1_600_000_000, stat.mtime.to_i
    assert_equal 750_000_000, stat.mtime.nsec
  end

  def test_unsafe_operation_path_is_rejected_before_writing
    File.binwrite(File.join(@left, "ok.txt"), "ok")
    preview = analyze
    unsafe_plan = FolderSync::SyncPlan.new(
      operations: [
        FolderSync::Operation.new(
          relative_path: "../escape.txt", kind: :copy_new, direction: :left_to_right, bytes: 2
        )
      ],
      issues: [],
      transfer_bytes: 2
    )
    assert_raises(FolderSync::Changed) { execute(preview, plan: unsafe_plan) }
    refute File.exist?(File.join(@dir, "escape.txt"))
  end
end
