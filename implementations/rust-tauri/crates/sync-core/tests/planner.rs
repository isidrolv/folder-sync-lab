use sync_core::*;

fn file(path: &str, hash: char, time: i64) -> Entry {
    Entry {
        relative_path: path.into(),
        kind: EntryKind::File,
        size_bytes: 4,
        modified_time: time,
        modified_time_subsec_nanos: 0,
        sha256: Some(hash.to_string().repeat(64)),
    }
}
fn snapshot(entries: Vec<Entry>) -> Snapshot {
    Snapshot {
        entries,
        issues: vec![],
    }
}
fn run(left: Vec<Entry>, right: Vec<Entry>) -> SyncPlan {
    plan(&snapshot(left), &snapshot(right), None, SyncMode::OneWay)
}

// These tests catch losing destination-only files or reversing source authority.
#[test]
fn one_way_retains_destination_only() {
    let p = run(vec![], vec![file("keep.txt", 'a', 1)]);
    assert_eq!(p.operations.len(), 1);
    assert_eq!(p.operations[0].kind, OperationKind::Unchanged);
    assert_eq!(p.transfer_bytes, 0);
}
#[test]
fn one_way_source_wins() {
    let p = run(vec![file("x.txt", 'a', 1)], vec![file("x.txt", 'b', 99)]);
    assert_eq!(p.operations[0].kind, OperationKind::Replace);
    assert_eq!(p.operations[0].direction, Some(Direction::LeftToRight));
    assert_eq!(p.transfer_bytes, 4);
}
#[test]
fn same_size_time_different_hash_is_changed() {
    let p = run(vec![file("x.txt", 'a', 1)], vec![file("x.txt", 'b', 1)]);
    assert_eq!(p.operations[0].kind, OperationKind::Replace);
}
#[test]
fn identical_content_is_unchanged_despite_timestamp() {
    let p = run(vec![file("x.txt", 'a', 1)], vec![file("x.txt", 'a', 99)]);
    assert_eq!(p.operations[0].kind, OperationKind::Unchanged);
    assert_eq!(p.transfer_bytes, 0);
}
#[test]
fn new_file_counts_bytes() {
    let p = run(vec![file("日本語/x.txt", 'a', 1)], vec![]);
    assert_eq!(p.operations[0].kind, OperationKind::CopyNew);
    assert_eq!(p.transfer_bytes, 4);
}
#[test]
fn empty_directory_is_created() {
    let directory = Entry {
        relative_path: "empty".into(),
        kind: EntryKind::Directory,
        size_bytes: 0,
        modified_time: 0,
        modified_time_subsec_nanos: 0,
        sha256: None,
    };
    let p = run(vec![directory], vec![]);
    assert_eq!(p.operations[0].kind, OperationKind::CreateDirectory);
    assert_eq!(p.transfer_bytes, 0);
}
#[test]
fn file_directory_collision_is_conflict() {
    let mut directory = file("folder", 'a', 1);
    directory.kind = EntryKind::Directory;
    directory.size_bytes = 0;
    directory.sha256 = None;
    let p = run(vec![file("folder", 'a', 1)], vec![directory]);
    assert_eq!(p.operations[0].kind, OperationKind::Conflict);
    assert_eq!(p.transfer_bytes, 0);
}
#[test]
fn unsafe_or_reserved_paths_block_plan() {
    for path in [
        "../escape",
        "C:/absolute",
        "a\\b",
        "/root",
        "a/../b",
        "NUL.txt",
        "a.",
        ".folder-sync-lab/data",
        "a//b",
    ] {
        let p = run(vec![file(path, 'a', 1)], vec![]);
        assert!(!p.issues.is_empty(), "accepted {path}");
        assert!(p.operations.is_empty());
    }
}
#[test]
fn case_collision_within_snapshot_blocks_plan() {
    let p = run(vec![file("A.txt", 'a', 1), file("a.txt", 'b', 1)], vec![]);
    assert!(!p.issues.is_empty());
    assert!(p.operations.is_empty());
}
#[test]
fn windows_case_match_is_not_a_second_file() {
    let p = run(vec![file("A.txt", 'a', 1)], vec![file("a.txt", 'b', 1)]);
    assert_eq!(p.operations.len(), 1);
    assert_eq!(p.operations[0].kind, OperationKind::Replace);
}
#[test]
fn invalid_timestamp_fraction_blocks_plan() {
    let mut entry = file("x.txt", 'a', 1);
    entry.modified_time_subsec_nanos = 1_000_000_000;
    let p = run(vec![entry], vec![]);
    assert!(!p.issues.is_empty());
    assert!(p.operations.is_empty());
}
#[test]
fn missing_hash_blocks_plan() {
    let mut entry = file("x.txt", 'a', 1);
    entry.sha256 = None;
    let p = run(vec![entry], vec![]);
    assert!(!p.issues.is_empty());
    assert!(p.operations.is_empty());
}
#[test]
fn scanner_issue_blocks_writes() {
    let left = Snapshot {
        entries: vec![file("x.txt", 'a', 1)],
        issues: vec![Issue {
            relative_path: Some("locked".into()),
            reason: "access denied".into(),
        }],
    };
    let p = plan(&left, &Snapshot::default(), None, SyncMode::OneWay);
    assert_eq!(p.issues.len(), 1);
    assert!(p.operations.is_empty());
}
#[test]
fn unfinished_two_way_never_falls_back_to_one_way() {
    let p = plan(
        &snapshot(vec![file("x", 'a', 1)]),
        &Snapshot::default(),
        None,
        SyncMode::TwoWay,
    );
    assert!(!p.issues.is_empty());
    assert!(p.operations.is_empty());
}
#[test]
fn conflicting_parent_never_plans_child_write() {
    let dir = Entry {
        relative_path: "parent".into(),
        kind: EntryKind::Directory,
        size_bytes: 0,
        modified_time: 0,
        modified_time_subsec_nanos: 0,
        sha256: None,
    };
    let p = run(
        vec![dir, file("parent/child", 'a', 1)],
        vec![file("parent", 'b', 1)],
    );
    assert_eq!(p.operations.len(), 1);
    assert_eq!(p.operations[0].kind, OperationKind::Conflict);
    assert_eq!(p.transfer_bytes, 0);
}
#[test]
fn implicit_source_directory_conflicts_with_destination_file() {
    let p = run(
        vec![file("parent/child.txt", 'a', 1)],
        vec![file("parent", 'b', 1)],
    );
    assert_eq!(p.operations.len(), 1);
    assert_eq!(p.operations[0].kind, OperationKind::Conflict);
    assert_eq!(p.transfer_bytes, 0);
}
#[test]
fn source_file_conflicts_with_implicit_destination_directory() {
    let p = run(
        vec![file("parent", 'a', 1)],
        vec![file("parent/child.txt", 'b', 1)],
    );
    assert_eq!(p.operations.len(), 1);
    assert_eq!(p.operations[0].kind, OperationKind::Conflict);
    assert_eq!(p.transfer_bytes, 0);
}
#[test]
fn inconsistent_snapshot_blocks_writes() {
    let p = run(
        vec![file("parent", 'a', 1), file("parent/child", 'b', 1)],
        vec![],
    );
    assert!(!p.issues.is_empty());
    assert!(p.operations.is_empty());
}
#[test]
fn byte_total_overflow_blocks_writes() {
    let mut first = file("first", 'a', 1);
    first.size_bytes = u64::MAX;
    let p = run(vec![first, file("second", 'a', 1)], vec![]);
    assert!(!p.issues.is_empty());
    assert!(p.operations.is_empty());
}
