"""Validation of folder pairs before any scan or write."""

from __future__ import annotations

import ntpath
import os
import re
import stat
from dataclasses import dataclass
from pathlib import Path

from . import volume
from .errors import ChangedError, InvalidRootError, UnsupportedError
from .fsmeta import has_unsupported_attributes, is_reparse_point

_DRIVE_RE = re.compile(r"^[A-Za-z]:$")


@dataclass(frozen=True)
class ValidatedRoot:
    path: Path
    identity: str

    def verify_identity(self, expected: str) -> None:
        verify_components(self.path)
        current = volume.volume_for_path(self.path)
        if current.identity != expected or current.identity != self.identity:
            raise ChangedError("Volume identity differs from validated profile")


@dataclass(frozen=True)
class ValidatedPair:
    left: ValidatedRoot
    right: ValidatedRoot


def verify_components(path: str | os.PathLike[str]) -> None:
    """Reject non-drive-letter paths and any reparse point in the path chain."""
    if os.name != "nt":
        raise UnsupportedError("Windows is required")
    raw = os.fspath(path)
    drive, rest = ntpath.splitdrive(raw)
    if not _DRIVE_RE.match(drive) or not rest.startswith(("\\", "/")):
        raise UnsupportedError("Only local drive-letter roots are supported")
    normalized = ntpath.abspath(raw)
    norm_drive, tail = ntpath.splitdrive(normalized)
    if not _DRIVE_RE.match(norm_drive):
        raise UnsupportedError("Only local drive-letter roots are supported")
    parts = [part for part in tail.replace("/", "\\").split("\\") if part]
    current = norm_drive + "\\"
    candidates = [current]
    for part in parts:
        current = ntpath.join(current, part)
        candidates.append(current)
    for candidate in candidates:
        try:
            meta = os.lstat(candidate)
        except OSError as exc:
            raise InvalidRootError(
                f"Root path component is unavailable: {candidate}"
            ) from exc
        if is_reparse_point(meta):
            raise InvalidRootError("Reparse points in the root path are unsupported")


def _validate_root(path: str | os.PathLike[str]) -> ValidatedRoot:
    absolute = Path(os.path.abspath(os.fspath(path)))
    verify_components(absolute)
    try:
        meta = os.lstat(absolute)
    except OSError as exc:
        raise InvalidRootError(f"Root is unavailable: {exc}") from exc
    if not stat.S_ISDIR(meta.st_mode) or has_unsupported_attributes(meta):
        raise InvalidRootError("Root must be an existing directory")
    try:
        canonical = Path(os.path.realpath(absolute))
    except OSError as exc:
        raise InvalidRootError(f"Root cannot be resolved: {exc}") from exc
    verify_components(canonical)
    info = volume.volume_for_path(canonical)
    return ValidatedRoot(path=canonical, identity=info.identity)


def validate_pair(
    left: str | os.PathLike[str], right: str | os.PathLike[str]
) -> ValidatedPair:
    if os.name != "nt":
        raise UnsupportedError("Windows is required")
    left_root = _validate_root(left)
    right_root = _validate_root(right)
    a = os.path.normcase(str(left_root.path))
    b = os.path.normcase(str(right_root.path))
    nested = (
        a == b
        or a.startswith(b.rstrip("\\") + "\\")
        or b.startswith(a.rstrip("\\") + "\\")
    )
    try:
        same = os.path.samefile(left_root.path, right_root.path)
    except OSError:
        same = False
    common_is_endpoint = False
    try:
        common = ntpath.commonpath([a, b])
        common_is_endpoint = common in (a, b)
    except ValueError:
        pass
    if nested or same or common_is_endpoint:
        raise InvalidRootError("Roots must be distinct and not nested")
    return ValidatedPair(left=left_root, right=right_root)
