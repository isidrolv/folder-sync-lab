# frozen_string_literal: true

require_relative "native"

module FolderSync
  module Windows
    # Cross-process exclusion only; this is not a recovery protocol. A process
    # may terminate after publication even when no mutex survives, so durable
    # journal state must be checked separately.
    module Lock
      NAME = "Global\\FolderSyncLab.Execution.v1"

      class Guard
        attr_reader :owner_thread

        def initialize(handle, abandoned)
          @handle = handle
          @abandoned = abandoned
          @owner_thread = Thread.current
          @released = false
          @mutex = Mutex.new
        end

        def was_abandoned?
          @abandoned
        end

        def released?
          @mutex.synchronize { @released }
        end

        def release
          @mutex.synchronize do
            return false if @released

            unless Thread.current == @owner_thread
              raise Error, "Lab lock can only be released by its owning thread"
            end

            released = Native.release_mutex(@handle)
            Native.close_handle(@handle)
            @released = true
            Thread.current.thread_variable_set(:folder_sync_lab_lock_held, false)
            unless released
              raise Error, "ReleaseMutex failed (Win32 error #{Native.last_error})"
            end

            true
          end
        end

        def close
          release
        end
      end

      module_function

      def acquire(timeout_ms = 0)
        timeout_ms = timeout_ms.to_i
        raise ArgumentError, "timeout must be non-negative" if timeout_ms.negative?

        if thread_holds_lock?
          raise Changed, "This thread already owns the synchronization lock"
        end

        handle = Native.create_mutex(NAME)
        result = Native.wait_for_single_object(handle, [timeout_ms, 0xFFFFFFFF].min)
        if result == Native::WAIT_OBJECT_0 || result == Native::WAIT_ABANDONED
          Thread.current.thread_variable_set(:folder_sync_lab_lock_held, true)
          return Guard.new(handle, result == Native::WAIT_ABANDONED)
        end

        error =
          if result == Native::WAIT_TIMEOUT
            Changed.new("Another synchronization is active")
          else
            Error.new("WaitForSingleObject failed (Win32 error #{Native.last_error})")
          end
        Native.close_handle(handle)
        raise error
      end

      def with_lock(timeout_ms = 0)
        guard = acquire(timeout_ms)
        begin
          yield guard
        ensure
          guard.release unless guard.released?
        end
      end

      def held_by_current_thread?
        thread_holds_lock?
      end

      def thread_holds_lock?
        Thread.current.thread_variable_get(:folder_sync_lab_lock_held) == true
      end
    end
  end
end
