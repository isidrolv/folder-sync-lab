# frozen_string_literal: true

module FolderSync
  # One-way cancellation and cooperative pause, checked between streaming blocks.
  class RunControl
    def initialize
      @mutex = Mutex.new
      @condition = ConditionVariable.new
      @paused = false
      @cancelled = false
    end

    def cancel
      @mutex.synchronize do
        @cancelled = true
        @condition.broadcast
      end
      nil
    end

    def pause
      @mutex.synchronize { @paused = true }
      nil
    end

    def resume
      @mutex.synchronize do
        @paused = false
        @condition.broadcast
      end
      nil
    end

    def cancelled?
      @mutex.synchronize { @cancelled }
    end

    def paused?
      @mutex.synchronize { @paused }
    end

    def checkpoint
      @mutex.synchronize do
        @condition.wait(@mutex) while @paused && !@cancelled
        raise Cancelled, "Operation cancelled" if @cancelled
      end
      nil
    end
  end
end
