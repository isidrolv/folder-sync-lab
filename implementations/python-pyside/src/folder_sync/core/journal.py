"""Durable per-operation journal records for publish/replace recovery."""

from __future__ import annotations

from dataclasses import dataclass
from enum import IntEnum
from typing import Any, Mapping

from .errors import ChangedError, ContractError
from .model import valid_sha256


class JournalStage(IntEnum):
    INTENT = 0
    TEMPORARY_VERIFIED = 1
    PUBLISHED = 2
    FINALIZED = 3

    @classmethod
    def from_column(cls, value: int) -> "JournalStage":
        try:
            return cls(int(value))
        except (TypeError, ValueError) as exc:
            raise ChangedError("Invalid journal state") from exc


_STAGE_NAMES = {
    "intent": JournalStage.INTENT,
    "temporary_verified": JournalStage.TEMPORARY_VERIFIED,
    "published": JournalStage.PUBLISHED,
    "finalized": JournalStage.FINALIZED,
}


@dataclass
class JournalIntent:
    operation_id: str
    run_id: str
    relative_path: str
    temporary_path: str
    expected_sha256: str
    stage: JournalStage = JournalStage.INTENT

    @classmethod
    def from_dict(cls, value: Mapping[str, Any]) -> "JournalIntent":
        if not isinstance(value, Mapping):
            raise ContractError("journal intent: expected object")
        required = {
            "operation_id",
            "run_id",
            "relative_path",
            "temporary_path",
            "expected_sha256",
            "stage",
        }
        keys = set(value.keys())
        if keys != required:
            raise ContractError("journal intent: invalid property set")
        for key in (
            "operation_id",
            "run_id",
            "relative_path",
            "temporary_path",
            "expected_sha256",
        ):
            if not isinstance(value[key], str):
                raise ContractError(f"journal intent.{key}: expected string")
        if not valid_sha256(value["expected_sha256"]):
            raise ContractError("journal intent.expected_sha256: invalid hash")
        stage_raw = value["stage"]
        if not isinstance(stage_raw, str) or stage_raw not in _STAGE_NAMES:
            raise ContractError("journal intent.stage: invalid stage")
        return cls(
            operation_id=value["operation_id"],
            run_id=value["run_id"],
            relative_path=value["relative_path"],
            temporary_path=value["temporary_path"],
            expected_sha256=value["expected_sha256"],
            stage=_STAGE_NAMES[stage_raw],
        )

    def to_dict(self) -> dict[str, Any]:
        return {
            "operation_id": self.operation_id,
            "run_id": self.run_id,
            "relative_path": self.relative_path,
            "temporary_path": self.temporary_path,
            "expected_sha256": self.expected_sha256,
            "stage": self.stage.name.lower(),
        }
