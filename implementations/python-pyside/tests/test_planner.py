from __future__ import annotations

import json

from folder_sync.core.model import (
    Baseline,
    Direction,
    Entry,
    EntryKind,
    Issue,
    OperationKind,
    Snapshot,
    SyncMode,
    SyncPlan,
)
from folder_sync.core.planner import plan, valid_path


def file(path: str, hash_char: str = "a", time: int = 1, size: int = 4) -> Entry:
    return Entry(
        relative_path=path,
        kind=EntryKind.FILE,
        size_bytes=size,
        modified_time=time,
        modified_time_subsec_nanos=0,
        sha256=hash_char * 64,
    )


def directory(path: str, time: int = 0) -> Entry:
    return Entry(
        relative_path=path,
        kind=EntryKind.DIRECTORY,
        size_bytes=0,
        modified_time=time,
        modified_time_subsec_nanos=0,
        sha256=None,
    )


def snapshot(entries: list[Entry], issues: list[Issue] | None = None) -> Snapshot:
    return Snapshot(entries=entries, issues=issues or [])


def run(
    left: list[Entry],
    right: list[Entry],
    mode: SyncMode = SyncMode.ONE_WAY,
    baseline: Baseline | None = None,
) -> SyncPlan:
    return plan(snapshot(left), snapshot(right), baseline, mode)


# --- safety rules from the shared design / reference -------------------------
def test_one_way_retains_destination_only() -> None:
    result = run([], [file("keep.txt", "a", 1)])
    assert len(result.operations) == 1
    assert result.operations[0].kind == OperationKind.UNCHANGED
    assert result.operations[0].direction is None
    assert result.transfer_bytes == 0
    assert result.issues == []


def test_one_way_source_wins() -> None:
    result = run([file("x.txt", "a", 1)], [file("x.txt", "b", 99)])
    assert result.operations[0].kind == OperationKind.REPLACE
    assert result.operations[0].direction == Direction.LEFT_TO_RIGHT
    assert result.transfer_bytes == 4
    assert result.operations[0].source_sha256 == "a" * 64
    assert result.operations[0].expected_destination_sha256 == "b" * 64


def test_same_size_time_different_hash_is_changed() -> None:
    result = run([file("x.txt", "a", 1)], [file("x.txt", "b", 1)])
    assert result.operations[0].kind == OperationKind.REPLACE


def test_identical_content_is_unchanged_despite_timestamp() -> None:
    result = run([file("x.txt", "a", 1)], [file("x.txt", "a", 99)])
    assert result.operations[0].kind == OperationKind.UNCHANGED
    assert result.transfer_bytes == 0


def test_new_file_counts_bytes() -> None:
    result = run([file("日本語/x.txt", "a", 1)], [])
    assert result.operations[0].kind == OperationKind.COPY_NEW
    assert result.operations[0].direction == Direction.LEFT_TO_RIGHT
    assert result.operations[0].destination_was_absent is True
    assert result.transfer_bytes == 4


def test_empty_directory_is_created() -> None:
    result = run([directory("empty")], [])
    assert result.operations[0].kind == OperationKind.CREATE_DIRECTORY
    assert result.operations[0].direction == Direction.LEFT_TO_RIGHT
    assert result.transfer_bytes == 0


def test_existing_directory_is_unchanged() -> None:
    result = run([directory("shared")], [directory("shared", time=99)])
    assert result.operations[0].kind == OperationKind.UNCHANGED
    assert result.operations[0].direction is None
    assert result.transfer_bytes == 0


def test_file_directory_collision_is_conflict() -> None:
    result = run([file("folder", "a", 1)], [directory("folder")])
    assert result.operations[0].kind == OperationKind.CONFLICT
    assert result.operations[0].direction is None
    assert result.transfer_bytes == 0


def test_unsafe_or_reserved_paths_block_plan() -> None:
    for path in [
        "../escape",
        "C:/absolute",
        "a\\b",
        "/root",
        "a/../b",
        "NUL.txt",
        "CON",
        "COM1.log",
        "LPT9",
        "a.",
        "a ",
        ".folder-sync-lab/data",
        ".FOLDER-SYNC-LAB/data",
        "a//b",
        "a\x01b",
    ]:
        result = run([file(path, "a", 1)], [])
        assert result.issues, f"accepted {path!r}"
        assert result.operations == [], f"planned writes for {path!r}"


def test_valid_path_accepts_internal_name_below_root() -> None:
    assert valid_path("project/.folder-sync-lab/user.txt")
    assert valid_path("café/日本語 archivo.txt")
    assert not valid_path(".folder-sync-lab")


def test_case_collision_within_snapshot_blocks_plan() -> None:
    result = run([file("A.txt", "a", 1), file("a.txt", "b", 1)], [])
    assert result.issues
    assert result.operations == []


def test_windows_case_match_is_not_a_second_file() -> None:
    result = run([file("A.txt", "a", 1)], [file("a.txt", "b", 1)])
    assert len(result.operations) == 1
    assert result.operations[0].relative_path == "A.txt"
    assert result.operations[0].kind == OperationKind.REPLACE


def test_invalid_timestamp_fraction_blocks_plan() -> None:
    entry = Entry(
        relative_path="x.txt",
        kind=EntryKind.FILE,
        size_bytes=4,
        modified_time=1,
        modified_time_subsec_nanos=1_000_000_000,
        sha256="a" * 64,
    )
    result = run([entry], [])
    assert result.issues
    assert result.operations == []


def test_missing_hash_blocks_plan() -> None:
    entry = Entry(
        relative_path="x.txt",
        kind=EntryKind.FILE,
        size_bytes=4,
        modified_time=1,
        modified_time_subsec_nanos=0,
        sha256=None,
    )
    result = run([entry], [])
    assert result.issues
    assert result.operations == []


def test_scanner_issue_blocks_writes() -> None:
    left = Snapshot(
        entries=[file("x.txt", "a", 1)],
        issues=[Issue("locked", "access denied")],
    )
    result = plan(left, Snapshot(), None, SyncMode.ONE_WAY)
    assert len(result.issues) == 1
    assert result.operations == []
    assert result.transfer_bytes == 0


def test_two_way_is_explicitly_blocked() -> None:
    result = run(
        [file("x.txt", "a", 1)],
        [file("x.txt", "a", 1)],
        mode=SyncMode.TWO_WAY,
    )
    assert result.issues
    assert result.operations == []
    assert result.transfer_bytes == 0
    with_baseline = plan(
        snapshot([file("x.txt", "a", 1)]),
        snapshot([file("x.txt", "b", 1)]),
        Baseline(hashes={"x.txt": "a" * 64}),
        SyncMode.TWO_WAY,
    )
    assert with_baseline.issues
    assert with_baseline.operations == []


def test_conflicting_parent_never_plans_child_write() -> None:
    result = run(
        [directory("parent"), file("parent/child", "a", 1)],
        [file("parent", "b", 1)],
    )
    assert len(result.operations) == 1
    assert result.operations[0].kind == OperationKind.CONFLICT
    assert result.transfer_bytes == 0


def test_implicit_source_directory_conflicts_with_destination_file() -> None:
    result = run(
        [file("parent/child.txt", "a", 1)],
        [file("parent", "b", 1)],
    )
    assert len(result.operations) == 1
    assert result.operations[0].kind == OperationKind.CONFLICT
    assert result.operations[0].relative_path == "parent"
    assert result.transfer_bytes == 0


def test_source_file_conflicts_with_implicit_destination_directory() -> None:
    result = run(
        [file("parent", "a", 1)],
        [file("parent/child.txt", "b", 1)],
    )
    assert len(result.operations) == 1
    assert result.operations[0].kind == OperationKind.CONFLICT
    assert result.operations[0].relative_path == "parent"
    assert result.transfer_bytes == 0


def test_inconsistent_snapshot_blocks_writes() -> None:
    result = run(
        [file("parent", "a", 1), file("parent/child", "b", 1)],
        [],
    )
    assert result.issues
    assert result.operations == []


def test_byte_total_overflow_blocks_writes() -> None:
    u64_max = (1 << 64) - 1
    first = file("first", "a", 1, size=u64_max)
    result = run([first, file("second", "a", 1)], [])
    assert result.issues
    assert result.operations == []
    assert result.transfer_bytes == 0


def test_plan_serializes_only_shared_schema_fields() -> None:
    result = run([file("x.txt", "a", 1)], [file("x.txt", "b", 99)])
    encoded = json.loads(json.dumps(result.to_dict()))
    assert encoded == {
        "operations": [
            {
                "relative_path": "x.txt",
                "kind": "replace",
                "direction": "left_to_right",
                "bytes": 4,
            }
        ],
        "issues": [],
        "transfer_bytes": 4,
    }
    assert set(encoded["operations"][0]) == {
        "relative_path",
        "kind",
        "direction",
        "bytes",
    }
