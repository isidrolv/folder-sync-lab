"""Thin ctypes bindings to the Win32 APIs used by the Python port.

Only standard-library modules are used.  All functions fail loudly when called
off Windows or when a Win32 call fails; callers translate those failures into
``SyncError`` subclasses.
"""

from __future__ import annotations

import ctypes
import os
from ctypes import wintypes
from dataclasses import dataclass

IS_WINDOWS = os.name == "nt"

_kernel32 = ctypes.WinDLL("kernel32", use_last_error=True) if IS_WINDOWS else None

GENERIC_READ = 0x80000000
FILE_SHARE_READ = 0x00000001
FILE_SHARE_WRITE = 0x00000002
FILE_SHARE_DELETE = 0x00000004
OPEN_EXISTING = 3
FILE_FLAG_OPEN_REPARSE_POINT = 0x00200000
FILE_ATTRIBUTE_NORMAL = 0x80
INVALID_HANDLE_VALUE = ctypes.c_void_p(-1).value

WAIT_OBJECT_0 = 0
WAIT_ABANDONED = 0x80
WAIT_TIMEOUT = 0x102
WAIT_FAILED = 0xFFFFFFFF
INFINITE = 0xFFFFFFFF

if IS_WINDOWS:
    _kernel32.CreateFileW.argtypes = [
        wintypes.LPCWSTR,
        wintypes.DWORD,
        wintypes.DWORD,
        ctypes.c_void_p,
        wintypes.DWORD,
        wintypes.DWORD,
        wintypes.HANDLE,
    ]
    _kernel32.CreateFileW.restype = wintypes.HANDLE
    _kernel32.CloseHandle.argtypes = [wintypes.HANDLE]
    _kernel32.CloseHandle.restype = wintypes.BOOL

    _kernel32.GetVolumePathNameW.argtypes = [
        wintypes.LPCWSTR,
        wintypes.LPWSTR,
        wintypes.DWORD,
    ]
    _kernel32.GetVolumePathNameW.restype = wintypes.BOOL
    _kernel32.GetDriveTypeW.argtypes = [wintypes.LPCWSTR]
    _kernel32.GetDriveTypeW.restype = wintypes.UINT
    _kernel32.GetVolumeNameForVolumeMountPointW.argtypes = [
        wintypes.LPCWSTR,
        wintypes.LPWSTR,
        wintypes.DWORD,
    ]
    _kernel32.GetVolumeNameForVolumeMountPointW.restype = wintypes.BOOL
    _kernel32.GetVolumeInformationW.argtypes = [
        wintypes.LPCWSTR,
        wintypes.LPWSTR,
        wintypes.DWORD,
        ctypes.POINTER(wintypes.DWORD),
        ctypes.POINTER(wintypes.DWORD),
        ctypes.POINTER(wintypes.DWORD),
        wintypes.LPWSTR,
        wintypes.DWORD,
    ]
    _kernel32.GetVolumeInformationW.restype = wintypes.BOOL

    _kernel32.CreateMutexW.argtypes = [
        ctypes.c_void_p,
        wintypes.BOOL,
        wintypes.LPCWSTR,
    ]
    _kernel32.CreateMutexW.restype = wintypes.HANDLE
    _kernel32.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
    _kernel32.WaitForSingleObject.restype = wintypes.DWORD
    _kernel32.ReleaseMutex.argtypes = [wintypes.HANDLE]
    _kernel32.ReleaseMutex.restype = wintypes.BOOL


def _raise_last_error() -> None:
    raise ctypes.WinError(ctypes.get_last_error())


def _require_windows() -> None:
    if not IS_WINDOWS:
        raise OSError("Windows is required")


@dataclass(frozen=True)
class RawVolumeInfo:
    drive_type: int
    identity: str
    filesystem: str


def read_volume_raw(path: str) -> RawVolumeInfo:
    """Return drive type, stable volume identity and filesystem name."""
    _require_windows()
    mount = ctypes.create_unicode_buffer(32768)
    if not _kernel32.GetVolumePathNameW(str(path), mount, len(mount)):
        _raise_last_error()
    drive_type = int(_kernel32.GetDriveTypeW(mount))
    guid = ctypes.create_unicode_buffer(128)
    if not _kernel32.GetVolumeNameForVolumeMountPointW(mount, guid, len(guid)):
        _raise_last_error()
    serial = wintypes.DWORD(0)
    max_component = wintypes.DWORD(0)
    flags = wintypes.DWORD(0)
    filesystem = ctypes.create_unicode_buffer(64)
    if not _kernel32.GetVolumeInformationW(
        mount,
        None,
        0,
        ctypes.byref(serial),
        ctypes.byref(max_component),
        ctypes.byref(flags),
        filesystem,
        len(filesystem),
    ):
        _raise_last_error()
    identity = f"{guid.value.lower()}:{serial.value:08x}"
    return RawVolumeInfo(
        drive_type=drive_type,
        identity=identity,
        filesystem=filesystem.value,
    )


def open_readonly_no_reparse(path: str) -> int:
    """Open a file read-only without following a reparse point.

    The handle shares only FILE_SHARE_READ, so concurrent writers are denied
    while the scanner hashes the file.  Returns a CRT file descriptor that owns
    the Win32 handle.
    """
    _require_windows()
    handle = _kernel32.CreateFileW(
        str(path),
        GENERIC_READ,
        FILE_SHARE_READ,
        None,
        OPEN_EXISTING,
        FILE_FLAG_OPEN_REPARSE_POINT | FILE_ATTRIBUTE_NORMAL,
        None,
    )
    if not handle or handle == INVALID_HANDLE_VALUE:
        _raise_last_error()
    import msvcrt

    try:
        return msvcrt.open_osfhandle(
            int(handle), os.O_RDONLY | getattr(os, "O_BINARY", 0)
        )
    except BaseException:
        _kernel32.CloseHandle(handle)
        raise


def create_mutex(name: str) -> int:
    _require_windows()
    handle = _kernel32.CreateMutexW(None, False, name)
    if not handle:
        _raise_last_error()
    return int(handle)


def wait_for_single_object(handle: int, timeout_ms: int) -> int:
    _require_windows()
    result = int(_kernel32.WaitForSingleObject(handle, int(timeout_ms)))
    if result == WAIT_FAILED:
        _raise_last_error()
    return result


def release_mutex(handle: int) -> None:
    _require_windows()
    if not _kernel32.ReleaseMutex(handle):
        _raise_last_error()


def close_handle(handle: int) -> None:
    _require_windows()
    if handle:
        _kernel32.CloseHandle(handle)
