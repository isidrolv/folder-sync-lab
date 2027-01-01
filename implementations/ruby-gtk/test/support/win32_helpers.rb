# frozen_string_literal: true

require "fiddle/import"
require "open3"

module TestSupport
  module Win32Helpers
    module Kernel32
      extend Fiddle::Importer
      dlload "kernel32.dll"
      extern "int SetFileAttributesW(void*, unsigned long)"
      extern "unsigned long GetFileAttributesW(void*)"
      extern "void* CreateFileW(void*, unsigned long, unsigned long, void*, unsigned long, unsigned long, void*)"
      extern "int CloseHandle(void*)"
    end

    FILE_ATTRIBUTE_HIDDEN = 0x2
    GENERIC_READ = 0x80000000
    OPEN_EXISTING = 3
    FILE_ATTRIBUTE_NORMAL = 0x80
    INVALID_HANDLE_VALUE = 0xFFFFFFFFFFFFFFFF

    module_function

    def wide(str)
      str.encode(Encoding::UTF_16LE) + "\u0000".encode(Encoding::UTF_16LE)
    end

    def hidden!(path)
      ok = Kernel32.SetFileAttributesW(wide(path), FILE_ATTRIBUTE_HIDDEN)
      raise "SetFileAttributesW failed for #{path}" if ok == 0
    end

    def attributes(path)
      Kernel32.GetFileAttributesW(wide(path)) & 0xFFFFFFFF
    end

    # Holds a read handle with share mode 0 so other opens fail with a sharing violation.
    def open_exclusive(path)
      handle = Kernel32.CreateFileW(
        wide(path), GENERIC_READ, 0, 0, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, 0
      )
      if handle.nil? || handle.to_i == 0 || (handle.to_i & INVALID_HANDLE_VALUE) == INVALID_HANDLE_VALUE
        raise "CreateFileW exclusive open failed for #{path}"
      end

      handle
    end

    def close_handle(handle)
      Kernel32.CloseHandle(handle)
    end

    def cmd_exe
      File.join(ENV.fetch("SystemRoot", "C:\\Windows"), "System32", "cmd.exe")
    end

    def create_junction(link_path, target_path)
      stdout, stderr, status = Open3.capture3(
        cmd_exe, "/D", "/C", "mklink", "/J",
        link_path.tr("/", "\\"), target_path.tr("/", "\\")
      )
      raise "mklink /J failed: #{stdout} #{stderr}" unless status.success?

      link_path
    end

    def remove_junction(path)
      return unless File.exist?(path) || File.symlink?(path)

      system(cmd_exe, "/D", "/C", "rmdir", path.tr("/", "\\"), out: File::NULL, err: File::NULL)
    end
  end
end
