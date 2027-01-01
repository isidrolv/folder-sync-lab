# frozen_string_literal: true

require_relative "test_helper"

class LockTest < Minitest::Test
  Lock = FolderSync::Windows::Lock
  Native = FolderSync::Windows::Native

  def setup
    @lib = File.expand_path("../lib", __dir__)
    @child_script = File.join(__dir__, "support", "lock_child.rb")
  end

  def run_child(mode, lock_name = nil)
    args = [RbConfig.ruby, "-I", @lib, @child_script, mode]
    args << lock_name if lock_name
    stdout, stderr, status = Open3.capture3(*args)
    assert status.success?, "child #{mode} failed: stdout=#{stdout.inspect} stderr=#{stderr.inspect}"
    stdout.strip
  end

  def with_lock_name(name)
    original = Lock::NAME
    Lock.send(:remove_const, :NAME)
    Lock.const_set(:NAME, name)
    yield
  ensure
    Lock.send(:remove_const, :NAME)
    Lock.const_set(:NAME, original)
  end

  def isolated_name
    "Global\\FolderSyncLab.RubyTest.#{Process.pid}.#{rand(1_000_000_000)}"
  end

  def shared_mutex_free?
    guard = Lock.acquire(0)
    guard.release
    true
  rescue FolderSync::Changed
    false
  end

  def exercise_exclusion(lock_name, child_name: nil)
    guard = Lock.acquire(0)
    refute guard.was_abandoned?
    assert_raises(FolderSync::Changed) { Lock.acquire(0) }
    assert_equal "blocked", run_child("blocked", child_name)
    guard.release
    assert guard.released?
    assert_equal "acquired", run_child("acquire", child_name)

    observer = Native.create_mutex(lock_name)
    begin
      assert_equal "abandoning", run_child("abandon", child_name)
      abandoned = Lock.acquire(0)
      assert abandoned.was_abandoned?, "crashed owner must trigger abandoned state"
      abandoned.release
    ensure
      Native.close_handle(observer)
    end
  end

  def test_shared_mutex_name_contract_and_fail_closed_behavior
    assert_equal "Global\\FolderSyncLab.Execution.v1", Lock::NAME
    if shared_mutex_free?
      guard = Lock.acquire(0)
      refute_nil guard.owner_thread
      guard.release
    else
      error = assert_raises(FolderSync::Changed) { Lock.acquire(0) }
      assert_includes error.message, "Another synchronization is active"
    end
  end

  def test_cross_process_exclusion_release_and_abandoned_state
    if shared_mutex_free?
      exercise_exclusion(Lock::NAME)
    else
      isolated = isolated_name
      with_lock_name(isolated) do
        exercise_exclusion(isolated, child_name: isolated)
      end
    end
  end

  def test_with_lock_releases_on_ensure
    isolated = isolated_name
    with_lock_name(isolated) do
      result = Lock.with_lock(0) do |guard|
        refute guard.was_abandoned?
        :done
      end
      assert_equal :done, result
      guard = Lock.acquire(0)
      refute guard.was_abandoned?
      guard.release
    end
  end

  def test_guard_cannot_be_released_from_another_thread
    isolated = isolated_name
    with_lock_name(isolated) do
      guard = Lock.acquire(0)
      error = Queue.new
      thread = Thread.new do
        guard.release
        error << :released
      rescue StandardError => e
        error << e
      end
      thread.join(2)
      assert_kind_of FolderSync::Error, error.pop
      guard.release
    end
  end
end
