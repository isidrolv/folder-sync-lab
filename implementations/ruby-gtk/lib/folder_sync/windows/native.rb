# frozen_string_literal: true

require "fiddle"
require "fiddle/import"

module FolderSync
  module Windows
    # Minimal Win32 bindings through Fiddle. No shell commands and no external
    # binaries are used for filesystem, volume, publish or mutex operations.
    module Native
      module Kernel32
        extend Fiddle::Importer
        dlload "kernel32.dll"

        extern "void* CreateMutexW(void*, int, void*)"
        extern "unsigned long WaitForSingleObject(void*, unsigned long)"
        extern "int ReleaseMutex(void*)"
        extern "int CloseHandle(void*)"
        extern "int MoveFileExW(void*, void*, unsigned long)"
        extern "unsigned long GetDriveTypeW(void*)"
        extern "int GetVolumePathNameW(void*, void*, unsigned long)"
        extern "int GetVolumeNameForVolumeMountPointW(void*, void*, unsigned long)"
        extern "int GetVolumeInformationW(void*, void*, unsigned long, void*, void*, void*, void*, unsigned long)"
        extern "int GetDiskFreeSpaceExW(void*, void*, void*, void*)"
        extern "unsigned long GetFileAttributesW(void*)"
        extern "int SetFileAttributesW(void*, unsigned long)"
        extern "void* CreateFileW(void*, unsigned long, unsigned long, void*, unsigned long, unsigned long, void*)"
      end

      FILE_ATTRIBUTE_DIRECTORY = 0x10
      FILE_ATTRIBUTE_REPARSE_POINT = 0x400
      FILE_ATTRIBUTE_ENCRYPTED = 0x4000
      FILE_ATTRIBUTE_OFFLINE = 0x1000
      FILE_ATTRIBUTE_RECALL_ON_OPEN = 0x40000
      FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS = 0x400000
      UNSUPPORTED_MASK = FILE_ATTRIBUTE_REPARSE_POINT | FILE_ATTRIBUTE_ENCRYPTED |
                         FILE_ATTRIBUTE_OFFLINE | FILE_ATTRIBUTE_RECALL_ON_OPEN |
                         FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
      INVALID_FILE_ATTRIBUTES = 0xFFFFFFFF

      WAIT_OBJECT_0 = 0x0
      WAIT_ABANDONED = 0x80
      WAIT_TIMEOUT = 0x102
      WAIT_FAILED = 0xFFFFFFFF

      MOVEFILE_REPLACE_EXISTING = 0x1
      MOVEFILE_WRITE_THROUGH = 0x8

      module_function

      def wide(str)
        str.to_s.encode(Encoding::UTF_16LE) + "\u0000".encode(Encoding::UTF_16LE)
      end

      def read_wide(buffer)
        buffer.force_encoding(Encoding::UTF_16LE).encode(Encoding::UTF_8).split("\u0000", 2).first.to_s
      end

      def last_error
        Fiddle.respond_to?(:win32_last_error) ? Fiddle.win32_last_error : Fiddle.last_error
      end

      def backslashes(path)
        path.to_s.tr("/", "\\")
      end

      def file_attributes(path)
        raw = Kernel32.GetFileAttributesW(wide(backslashes(path))) & 0xFFFFFFFF
        raw == INVALID_FILE_ATTRIBUTES ? nil : raw
      end

      def set_file_attributes(path, attrs)
        Kernel32.SetFileAttributesW(wide(backslashes(path)), attrs) != 0
      end

      def volume_path_name(path)
        buffer = "\0".b * (32_768 * 2)
        ok = Kernel32.GetVolumePathNameW(wide(backslashes(path)), buffer, 32_768)
        raise Error, "GetVolumePathNameW failed (Win32 error #{last_error})" if ok.zero?

        read_wide(buffer)
      end

      def drive_type(mount_point)
        Kernel32.GetDriveTypeW(wide(backslashes(mount_point))) & 0xFFFFFFFF
      end

      def volume_name_for_mount_point(mount_point)
        buffer = "\0".b * (128 * 2)
        ok = Kernel32.GetVolumeNameForVolumeMountPointW(wide(backslashes(mount_point)), buffer, 128)
        raise Error, "GetVolumeNameForVolumeMountPointW failed (Win32 error #{last_error})" if ok.zero?

        read_wide(buffer)
      end

      def volume_information(mount_point)
        serial = "\0".b * 4
        max_component = "\0".b * 4
        flags = "\0".b * 4
        filesystem = "\0".b * (64 * 2)
        ok = Kernel32.GetVolumeInformationW(
          wide(backslashes(mount_point)), 0, 0, serial, max_component, flags, filesystem, 64
        )
        raise Error, "GetVolumeInformationW failed (Win32 error #{last_error})" if ok.zero?

        [read_wide(filesystem), serial.unpack1("L<")]
      end

      def disk_free_space(mount_point)
        available = "\0".b * 8
        total = "\0".b * 8
        free = "\0".b * 8
        ok = Kernel32.GetDiskFreeSpaceExW(
          wide(backslashes(mount_point)), available, total, free
        )
        raise Error, "GetDiskFreeSpaceExW failed (Win32 error #{last_error})" if ok.zero?

        [available.unpack1("Q<"), total.unpack1("Q<"), free.unpack1("Q<")]
      end

      def move_file_ex(source, destination, replace:)
        flags = MOVEFILE_WRITE_THROUGH
        flags |= MOVEFILE_REPLACE_EXISTING if replace
        ok = Kernel32.MoveFileExW(wide(backslashes(source)), wide(backslashes(destination)), flags)
        return true unless ok.zero?

        raise Error, "MoveFileExW failed (Win32 error #{last_error})"
      end

      def create_mutex(name)
        handle = Kernel32.CreateMutexW(0, 0, wide(name))
        raise Error, "CreateMutexW failed (Win32 error #{last_error})" if handle.nil? || handle.to_i.zero?

        handle
      end

      def wait_for_single_object(handle, timeout_ms)
        Kernel32.WaitForSingleObject(handle, timeout_ms) & 0xFFFFFFFF
      end

      def release_mutex(handle)
        Kernel32.ReleaseMutex(handle) != 0
      end

      def close_handle(handle)
        Kernel32.CloseHandle(handle) != 0
      end
    end
  end
end
