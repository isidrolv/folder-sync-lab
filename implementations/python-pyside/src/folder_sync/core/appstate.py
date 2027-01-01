"""Application state location and stable per-pair profile identifiers."""

from __future__ import annotations

import hashlib
import os
from pathlib import Path

from .paths import ValidatedPair


def default_db_path() -> Path:
    override = os.environ.get("FOLDER_SYNC_LAB_DB")
    if override:
        return Path(override)
    local = os.environ.get("LOCALAPPDATA")
    base = Path(local) if local else Path.home() / "AppData" / "Local"
    return base / "FolderSyncLab" / "python-pyside" / "state.db"


def profile_id_for(pair: ValidatedPair) -> str:
    left = os.path.normcase(str(pair.left.path))
    right = os.path.normcase(str(pair.right.path))
    digest = hashlib.sha256(f"{left}\n{right}".encode("utf-8")).hexdigest()
    return f"profile-{digest[:32]}"
