from __future__ import annotations

import copy
import json
from pathlib import Path

import pytest
from jsonschema import Draft202012Validator

from folder_sync.core.errors import ContractError
from folder_sync.core.model import (
    Baseline,
    Entry,
    Snapshot,
    SyncMode,
    SyncPlan,
)
from folder_sync.core.planner import plan


def _load(path: Path):
    return json.loads(path.read_text(encoding="utf-8"))


def _suite(repo_root: Path) -> tuple[dict, dict]:
    schema = _load(repo_root / "spec/schemas/scenario-v1.schema.json")
    return schema, Draft202012Validator(schema)


def _parse_scenario(raw: dict) -> dict:
    expected_keys = {"name", "stage", "mode", "left", "right", "baseline", "expected"}
    if set(raw.keys()) != expected_keys:
        raise ContractError("scenario: invalid property set")
    if not isinstance(raw["name"], str) or not raw["name"]:
        raise ContractError("scenario.name: expected non-empty string")
    if raw["stage"] not in ("active", "planned"):
        raise ContractError("scenario.stage: invalid value")
    if raw["mode"] not in (SyncMode.ONE_WAY.value, SyncMode.TWO_WAY.value):
        raise ContractError("scenario.mode: invalid value")
    baseline_raw = raw["baseline"]
    baseline = None if baseline_raw is None else Baseline.from_dict(baseline_raw)
    return {
        "name": raw["name"],
        "stage": raw["stage"],
        "mode": SyncMode(raw["mode"]),
        "left": Snapshot.from_dict(raw["left"]),
        "right": Snapshot.from_dict(raw["right"]),
        "baseline": baseline,
        "expected": SyncPlan.from_dict(raw["expected"]),
    }


def test_schema_rejects_timestamp_outside_contract(repo_root: Path) -> None:
    _, validator = _suite(repo_root)
    fixture = _load(repo_root / "spec/scenarios/unidirectional.json")
    fixture["scenarios"][0]["left"]["entries"][0]["modified_time"] = (
        9223372036854775808
    )
    assert not validator.is_valid(fixture)


def test_schema_accepts_precise_fraction_and_rejects_out_of_range(
    repo_root: Path,
) -> None:
    _, validator = _suite(repo_root)
    fixture = _load(repo_root / "spec/scenarios/unidirectional.json")
    fixture["scenarios"][0]["left"]["entries"][0][
        "modified_time_subsec_nanos"
    ] = 750_000_000
    assert validator.is_valid(fixture)
    fixture["scenarios"][0]["left"]["entries"][0][
        "modified_time_subsec_nanos"
    ] = 1_000_000_000
    assert not validator.is_valid(fixture)


def test_strict_model_parser_matches_schema_constraints() -> None:
    base = {
        "relative_path": "file.txt",
        "kind": "file",
        "size_bytes": 0,
        "modified_time": 0,
        "sha256": "a" * 64,
    }
    assert Entry.from_dict(base).sha256 == "a" * 64
    with pytest.raises(ContractError):
        Entry.from_dict({**base, "extra": 1})
    with pytest.raises(ContractError):
        Entry.from_dict({**base, "sha256": "A" * 64})
    with pytest.raises(ContractError):
        Entry.from_dict({**base, "sha256": "a" * 63})
    with pytest.raises(ContractError):
        Entry.from_dict({**base, "size_bytes": -1})
    with pytest.raises(ContractError):
        Entry.from_dict({**base, "size_bytes": True})
    with pytest.raises(ContractError):
        Entry.from_dict({**base, "kind": "symlink"})
    with pytest.raises(ContractError):
        Entry.from_dict({**base, "modified_time_subsec_nanos": 1_000_000_000})
    without_optional = dict(base)
    assert Entry.from_dict(without_optional).modified_time_subsec_nanos == 0


def test_shared_contracts_validate_and_active_scenarios_match(
    repo_root: Path,
) -> None:
    schema, validator = _suite(repo_root)
    assert schema["properties"]["version"]["const"] == 1
    active = 0
    planned = 0
    saw_two_way = 0
    for filename in ("unidirectional.json", "bidirectional.json"):
        raw_suite = _load(repo_root / "spec/scenarios" / filename)
        errors = sorted(
            validator.iter_errors(raw_suite), key=lambda error: list(error.path)
        )
        assert not errors, f"{filename}: {[error.message for error in errors]}"
        assert raw_suite["version"] == 1
        assert set(raw_suite.keys()) == {"version", "scenarios"}
        for raw in raw_suite["scenarios"]:
            scenario = _parse_scenario(raw)
            if scenario["mode"] == SyncMode.TWO_WAY:
                saw_two_way += 1
                result = plan(
                    scenario["left"],
                    scenario["right"],
                    scenario["baseline"],
                    scenario["mode"],
                )
                assert result.issues, scenario["name"]
                assert result.operations == [], scenario["name"]
            if scenario["stage"] == "planned":
                planned += 1
                continue
            active += 1
            result = plan(
                scenario["left"],
                scenario["right"],
                scenario["baseline"],
                scenario["mode"],
            )
            assert result == scenario["expected"], scenario["name"]
            assert result.to_dict() == scenario["expected"].to_dict(), scenario["name"]
    assert active == 3
    assert planned == 2
    assert saw_two_way == 2


def test_schema_rejects_unknown_scenario_property(repo_root: Path) -> None:
    _, validator = _suite(repo_root)
    fixture = _load(repo_root / "spec/scenarios/unidirectional.json")
    mutated = copy.deepcopy(fixture)
    mutated["scenarios"][0]["unexpected"] = True
    assert not validator.is_valid(mutated)
