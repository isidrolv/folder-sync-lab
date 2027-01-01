"""Volume identity and capacity information for local Windows drives."""

from __future__ import annotations

import os
import shutil
from dataclasses import dataclass

from ..windows import native
from .errors import SyncError, UnsupportedError


@dataclass(frozen=True)
class VolumeInfo:
    identity: str
    filesystem: str
    total_bytes: int
    free_bytes: int
    available_bytes: int
    used_bytes: int

    def to_dict(self) -> dict[str, object]:
        return {
            "identity": self.identity,
            "filesystem": self.filesystem,
            "total_bytes": self.total_bytes,
            "free_bytes": self.free_bytes,
            "available_bytes": self.available_bytes,
            "used_bytes": self.used_bytes,
        }


def volume_for_path(path: str | os.PathLike[str]) -> VolumeInfo:
    """Read volume identity (Win32) and capacity (``shutil.disk_usage``)."""
    if os.name != "nt":
        raise UnsupportedError("Windows is required")
    source = os.fspath(path)
    try:
        raw = native.read_volume_raw(source)
    except OSError as exc:
        raise SyncError(f"Volume lookup failed: {exc}") from exc
    if raw.drive_type not in (2, 3):
        raise UnsupportedError("Only fixed/removable local volumes are supported")
    if raw.filesystem.lower() not in ("ntfs", "exfat"):
        raise UnsupportedError(f"Unsupported filesystem: {raw.filesystem}")
    try:
        usage = shutil.disk_usage(source)
    except OSError as exc:
        raise SyncError(f"Disk usage lookup failed: {exc}") from exc
    total = int(usage.total)
    free = int(usage.free)
    used = max(0, total - free)
    return VolumeInfo(
        identity=raw.identity,
        filesystem=raw.filesystem,
        total_bytes=total,
        free_bytes=free,
        available_bytes=free,
        used_bytes=used,
    )


def volume_info(root) -> VolumeInfo:
    """Re-verify a validated root and return fresh volume information."""
    root.verify_identity(root.identity)
    return volume_for_path(root.path)
