"""Local SQLite persistence for profiles, runs, baselines and journal records.

The physical schema and version number mirror the reference contract:
application id ``1179864130``, ``user_version`` 3, tables ``profiles``, ``runs``,
``baseline`` and ``journal``.  Each implementation keeps its own database file;
the store never adopts a foreign or future-version database.
"""

from __future__ import annotations

import json
import os
import sqlite3
import threading
from contextlib import contextmanager
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Iterator, Mapping

from .errors import ChangedError, ContractError, DatabaseError, SyncError, UnsupportedError
from .journal import JournalIntent, JournalStage
from .model import Baseline, SyncMode, valid_sha256
from .planner import valid_path, valid_temporary_for

APPLICATION_ID = 1_179_864_130
SCHEMA_VERSION = 3


@dataclass
class Profile:
    id: str
    left_path: Path
    right_path: Path
    left_volume: str
    right_volume: str
    mode: SyncMode = SyncMode.ONE_WAY

    def to_dict(self) -> dict[str, Any]:
        return {
            "id": self.id,
            "left_path": str(self.left_path),
            "right_path": str(self.right_path),
            "left_volume": self.left_volume,
            "right_volume": self.right_volume,
            "mode": self.mode.value,
        }

    @classmethod
    def from_dict(cls, value: object) -> "Profile":
        if not isinstance(value, Mapping):
            raise ContractError("profile: expected object")
        required = {"id", "left_path", "right_path", "left_volume", "right_volume"}
        allowed = required | {"mode"}
        keys = set(value.keys())
        if not required <= keys or not keys <= allowed:
            raise ContractError("profile: invalid property set")
        for key in required:
            if not isinstance(value[key], str):
                raise ContractError(f"profile.{key}: expected string")
        mode_raw = value.get("mode", SyncMode.ONE_WAY.value)
        if mode_raw not in (SyncMode.ONE_WAY.value, SyncMode.TWO_WAY.value):
            raise ContractError("profile.mode: unsupported value")
        return cls(
            id=value["id"],
            left_path=Path(value["left_path"]),
            right_path=Path(value["right_path"]),
            left_volume=value["left_volume"],
            right_volume=value["right_volume"],
            mode=SyncMode(mode_raw),
        )


@dataclass(frozen=True)
class VerifiedEntry:
    relative_path: str
    hash: str | None

    @classmethod
    def matching(
        cls, path: str, left: str | None, right: str | None
    ) -> "VerifiedEntry":
        valid_hash = left is None or valid_sha256(left)
        if left != right or not valid_hash or not valid_path(path):
            raise ChangedError(
                "Baseline entry must be safe and identical on both sides"
            )
        return cls(relative_path=path, hash=left)


def _json_dumps(value: object) -> str:
    return json.dumps(value, ensure_ascii=False, separators=(",", ":"))


class Store:
    def __init__(self, connection: sqlite3.Connection, path: Path) -> None:
        self._conn = connection
        self._path = path
        self._lock = threading.RLock()
        self._closed = False

    # ------------------------------------------------------------------ open
    @classmethod
    def open(cls, path: str | os.PathLike[str]) -> "Store":
        db_path = Path(path)
        connection = sqlite3.connect(
            str(db_path),
            isolation_level=None,
            check_same_thread=False,
            timeout=5.0,
        )
        try:
            connection.execute("PRAGMA busy_timeout = 5000")
            application = int(
                connection.execute("PRAGMA application_id").fetchone()[0]
            )
            version = int(connection.execute("PRAGMA user_version").fetchone()[0])
            tables = int(
                connection.execute(
                    "SELECT count(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'"
                ).fetchone()[0]
            )
            fresh = application == 0 and version == 0 and tables == 0
            if not fresh and (
                application != APPLICATION_ID
                or not (1 <= version <= SCHEMA_VERSION)
            ):
                raise UnsupportedError(
                    "Unknown database owner or unsupported schema version"
                )
            connection.execute("PRAGMA foreign_keys = ON")
            cls._migrate(connection, version)
            connection.execute("PRAGMA journal_mode = WAL").fetchone()
            connection.execute("PRAGMA synchronous = FULL")
            return cls(connection, db_path)
        except BaseException:
            connection.close()
            raise

    @staticmethod
    def _migrate(connection: sqlite3.Connection, version: int) -> None:
        connection.execute("BEGIN IMMEDIATE")
        try:
            if version == 0:
                connection.execute(
                    "CREATE TABLE profiles(id TEXT PRIMARY KEY NOT NULL, data TEXT NOT NULL)"
                )
            if version < 2:
                connection.execute(
                    "CREATE TABLE runs(id TEXT PRIMARY KEY NOT NULL, profile_id TEXT NOT NULL REFERENCES profiles(id))"
                )
                connection.execute(
                    "CREATE TABLE baseline(profile_id TEXT NOT NULL REFERENCES profiles(id), relative_path TEXT NOT NULL, hash TEXT, PRIMARY KEY(profile_id, relative_path))"
                )
            if version < 3:
                connection.execute(
                    "CREATE TABLE journal(operation_id TEXT PRIMARY KEY NOT NULL, run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE, data TEXT NOT NULL, stage INTEGER NOT NULL CHECK(stage BETWEEN 0 AND 3))"
                )
                connection.execute(
                    "CREATE INDEX journal_run_idx ON journal(run_id)"
                )
            connection.execute(f"PRAGMA application_id = {APPLICATION_ID}")
            connection.execute(f"PRAGMA user_version = {SCHEMA_VERSION}")
            connection.execute("COMMIT")
        except BaseException:
            try:
                connection.execute("ROLLBACK")
            except sqlite3.Error:
                pass
            raise

    def close(self) -> None:
        with self._lock:
            if not self._closed:
                self._closed = True
                self._conn.close()

    def __enter__(self) -> "Store":
        return self

    def __exit__(self, *exc_info: object) -> bool:
        self.close()
        return False

    @contextmanager
    def _tx(self) -> Iterator[sqlite3.Connection]:
        with self._lock:
            self._conn.execute("BEGIN IMMEDIATE")
            try:
                yield self._conn
            except BaseException:
                try:
                    self._conn.execute("ROLLBACK")
                except sqlite3.Error:
                    pass
                raise
            else:
                try:
                    self._conn.execute("COMMIT")
                except BaseException:
                    try:
                        self._conn.execute("ROLLBACK")
                    except sqlite3.Error:
                        pass
                    raise

    # -------------------------------------------------------------- profiles
    def save_profile(self, profile: Profile) -> None:
        if (
            not profile.id.strip()
            or not profile.left_volume
            or not profile.right_volume
            or not profile.left_path.is_absolute()
            or not profile.right_path.is_absolute()
        ):
            raise ChangedError(
                "Profile needs an id, absolute paths and volume identities"
            )
        try:
            with self._tx() as connection:
                row = connection.execute(
                    "SELECT data FROM profiles WHERE id=?", (profile.id,)
                ).fetchone()
                old: Profile | None = None
                if row is not None:
                    old = Profile.from_dict(json.loads(row[0]))
                if old is not None and old != profile:
                    pending = int(
                        connection.execute(
                            "SELECT count(*) FROM journal j JOIN runs r ON j.run_id=r.id WHERE r.profile_id=? AND j.stage<3",
                            (profile.id,),
                        ).fetchone()[0]
                    )
                    if pending != 0:
                        raise ChangedError(
                            "Profile has pending recovery operations"
                        )
                    connection.execute(
                        "DELETE FROM baseline WHERE profile_id=?", (profile.id,)
                    )
                    connection.execute(
                        "DELETE FROM runs WHERE profile_id=?", (profile.id,)
                    )
                connection.execute(
                    "INSERT INTO profiles(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data",
                    (profile.id, _json_dumps(profile.to_dict())),
                )
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc
        except (json.JSONDecodeError, ContractError) as exc:
            raise ContractError(f"Stored profile is invalid: {exc}") from exc

    def load_profile(self, profile_id: str) -> Profile | None:
        try:
            with self._lock:
                row = self._conn.execute(
                    "SELECT data FROM profiles WHERE id=?", (profile_id,)
                ).fetchone()
            if row is None:
                return None
            return Profile.from_dict(json.loads(row[0]))
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc
        except (json.JSONDecodeError, ContractError) as exc:
            raise ContractError(f"Stored profile is invalid: {exc}") from exc

    # ------------------------------------------------------------------ runs
    def begin_run(self, run: str, profile: str) -> None:
        if not run.strip():
            raise ChangedError("Run id cannot be empty")
        try:
            with self._lock:
                cursor = self._conn.execute(
                    "INSERT INTO runs(id,profile_id) SELECT ?,p.id FROM profiles p WHERE p.id=? AND NOT EXISTS (SELECT 1 FROM journal j JOIN runs r ON r.id=j.run_id WHERE r.profile_id=p.id AND j.stage<3)",
                    (run, profile),
                )
                inserted = cursor.rowcount
            if inserted != 1:
                raise ChangedError("Profile missing or has pending recovery")
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc

    # -------------------------------------------------------------- baseline
    def load_baseline(self, profile_id: str) -> Baseline:
        try:
            with self._lock:
                exists = self._conn.execute(
                    "SELECT 1 FROM profiles WHERE id=?", (profile_id,)
                ).fetchone()
                if exists is None:
                    raise ChangedError("Profile no longer exists")
                rows = self._conn.execute(
                    "SELECT relative_path,hash FROM baseline WHERE profile_id=? ORDER BY relative_path",
                    (profile_id,),
                ).fetchall()
            return Baseline(hashes={path: value for path, value in rows})
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc

    def commit_verified(
        self, run: str, entries: list[VerifiedEntry] | tuple[VerifiedEntry, ...]
    ) -> None:
        try:
            with self._tx() as connection:
                row = connection.execute(
                    "SELECT profile_id FROM runs WHERE id=?", (run,)
                ).fetchone()
                if row is None:
                    raise ChangedError("Unknown or invalidated run")
                profile = row[0]
                blocked = int(
                    connection.execute(
                        "SELECT EXISTS(SELECT 1 FROM journal j JOIN runs r ON r.id=j.run_id WHERE r.profile_id=? AND j.stage<3) OR EXISTS(SELECT 1 FROM runs newer WHERE newer.profile_id=? AND newer.rowid > (SELECT rowid FROM runs WHERE id=?))",
                        (profile, profile, run),
                    ).fetchone()[0]
                )
                if blocked != 0:
                    raise ChangedError("Run is stale or recovery is pending")
                for entry in entries:
                    connection.execute(
                        "INSERT INTO baseline(profile_id,relative_path,hash) VALUES(?,?,?) ON CONFLICT(profile_id,relative_path) DO UPDATE SET hash=excluded.hash",
                        (profile, entry.relative_path, entry.hash),
                    )
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc

    # ----------------------------------------------------------------- journal
    def record_intent(self, intent: JournalIntent) -> None:
        if (
            not intent.operation_id.strip()
            or not intent.run_id.strip()
            or intent.stage != JournalStage.INTENT
            or not valid_temporary_for(
                intent.relative_path, intent.temporary_path
            )
            or intent.relative_path.lower() == intent.temporary_path.lower()
            or not valid_sha256(intent.expected_sha256)
        ):
            raise ChangedError("Invalid journal intent")
        try:
            with self._lock:
                cursor = self._conn.execute(
                    "INSERT INTO journal(operation_id,run_id,data,stage) "
                    "SELECT ?, r.id, ?, 0 FROM runs r WHERE r.id=? AND r.rowid=(SELECT MAX(newer.rowid) FROM runs newer WHERE newer.profile_id=r.profile_id) AND NOT EXISTS "
                    "(SELECT 1 FROM journal j JOIN runs previous ON previous.id=j.run_id WHERE previous.profile_id=r.profile_id AND j.stage<3)",
                    (
                        intent.operation_id,
                        _json_dumps(intent.to_dict()),
                        intent.run_id,
                    ),
                )
                written = cursor.rowcount
            if written != 1:
                raise ChangedError(
                    "Run missing or profile has pending recovery"
                )
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc

    def advance_intent(
        self, operation_id: str, from_stage: JournalStage, to_stage: JournalStage
    ) -> None:
        a = int(from_stage)
        b = int(to_stage)
        if b != a + 1 or to_stage == JournalStage.FINALIZED:
            raise ChangedError("Invalid journal transition")
        try:
            with self._lock:
                cursor = self._conn.execute(
                    "UPDATE journal SET stage=? WHERE operation_id=? AND stage=?",
                    (b, operation_id, a),
                )
                affected = cursor.rowcount
            if affected != 1:
                raise ChangedError(
                    "Journal state changed or operation not found"
                )
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc

    def abort_intent(self, operation_id: str) -> None:
        """Forget an intent that never reached publication and left no temp."""
        try:
            with self._lock:
                cursor = self._conn.execute(
                    "DELETE FROM journal WHERE operation_id=? AND stage<2",
                    (operation_id,),
                )
                affected = cursor.rowcount
            if affected != 1:
                raise ChangedError(
                    "Journal state changed or operation not found"
                )
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc

    def pending_intents(self, profile_id: str) -> list[JournalIntent]:
        try:
            with self._lock:
                rows = self._conn.execute(
                    "SELECT j.data,j.stage FROM journal j JOIN runs r ON j.run_id=r.id WHERE r.profile_id=? AND j.stage<3 ORDER BY j.operation_id",
                    (profile_id,),
                ).fetchall()
            intents: list[JournalIntent] = []
            for data, stage_column in rows:
                intent = JournalIntent.from_dict(json.loads(data))
                intent.stage = JournalStage.from_column(stage_column)
                intents.append(intent)
            return intents
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc
        except json.JSONDecodeError as exc:
            raise ContractError(f"Stored journal record is invalid: {exc}") from exc

    def finalize_intent(self, operation_id: str, verified: VerifiedEntry) -> None:
        try:
            with self._tx() as connection:
                row = connection.execute(
                    "SELECT j.data,r.profile_id FROM journal j JOIN runs r ON r.id=j.run_id WHERE j.operation_id=? AND j.stage=2",
                    (operation_id,),
                ).fetchone()
                if row is None:
                    raise ChangedError("Operation is not published")
                intent = JournalIntent.from_dict(json.loads(row[0]))
                profile = row[1]
                if (
                    verified.relative_path != intent.relative_path
                    or verified.hash is None
                    or verified.hash != intent.expected_sha256
                ):
                    raise ChangedError(
                        "Verified result does not match intent"
                    )
                connection.execute(
                    "INSERT INTO baseline(profile_id,relative_path,hash) VALUES(?,?,?) ON CONFLICT(profile_id,relative_path) DO UPDATE SET hash=excluded.hash",
                    (profile, verified.relative_path, verified.hash),
                )
                cursor = connection.execute(
                    "UPDATE journal SET stage=3 WHERE operation_id=? AND stage=2",
                    (operation_id,),
                )
                if cursor.rowcount != 1:
                    raise ChangedError("Journal state changed or operation not found")
        except sqlite3.Error as exc:
            raise DatabaseError(f"Database: {exc}") from exc
        except json.JSONDecodeError as exc:
            raise ContractError(f"Stored journal record is invalid: {exc}") from exc
