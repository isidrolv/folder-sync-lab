# frozen_string_literal: true

require_relative "test_helper"

class ControlTest < Minitest::Test
  def test_default_checkpoint_passes
    control = FolderSync::RunControl.new
    assert_nil control.checkpoint
    refute control.paused?
    refute control.cancelled?
  end

  def test_pause_blocks_checkpoint_until_resume
    control = FolderSync::RunControl.new
    control.pause
    outcome = Queue.new
    thread = Thread.new do
      control.checkpoint
      outcome << :passed
    rescue FolderSync::Cancelled
      outcome << :cancelled
    end
    sleep 0.05
    assert thread.alive?, "paused checkpoint must block"
    control.resume
    thread.join(2)
    assert_equal :passed, outcome.pop
  end

  def test_cancel_wakes_paused_checkpoint
    control = FolderSync::RunControl.new
    control.pause
    outcome = Queue.new
    thread = Thread.new do
      control.checkpoint
      outcome << :passed
    rescue FolderSync::Cancelled
      outcome << :cancelled
    end
    sleep 0.05
    assert thread.alive?
    control.cancel
    thread.join(2)
    assert_equal :cancelled, outcome.pop
  end

  def test_cancel_is_sticky_after_resume
    control = FolderSync::RunControl.new
    control.cancel
    control.resume
    assert_raises(FolderSync::Cancelled) { control.checkpoint }
  end
end
