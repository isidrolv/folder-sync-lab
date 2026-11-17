use serde::Deserialize;
use sync_core::*;

const ROOT: &str = "../../../../";

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Suite {
    version: u32,
    scenarios: Vec<Scenario>,
}
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Scenario {
    name: String,
    stage: String,
    mode: SyncMode,
    left: Snapshot,
    right: Snapshot,
    baseline: Option<Baseline>,
    expected: SyncPlan,
}

#[test]
fn schema_rejects_timestamp_outside_rust_contract() {
    let root = std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join(ROOT);
    let schema: serde_json::Value = serde_json::from_slice(
        &std::fs::read(root.join("spec/schemas/scenario-v1.schema.json")).unwrap(),
    )
    .unwrap();
    let validator = jsonschema::validator_for(&schema).unwrap();
    let mut fixture: serde_json::Value = serde_json::from_slice(
        &std::fs::read(root.join("spec/scenarios/unidirectional.json")).unwrap(),
    )
    .unwrap();
    fixture["scenarios"][0]["left"]["entries"][0]["modified_time"] =
        serde_json::json!(9223372036854775808_u64);
    assert!(!validator.is_valid(&fixture));
}

#[test]
fn schema_accepts_precise_fraction_and_rejects_out_of_range() {
    let root = std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join(ROOT);
    let schema: serde_json::Value = serde_json::from_slice(
        &std::fs::read(root.join("spec/schemas/scenario-v1.schema.json")).unwrap(),
    )
    .unwrap();
    let validator = jsonschema::validator_for(&schema).unwrap();
    let mut fixture: serde_json::Value = serde_json::from_slice(
        &std::fs::read(root.join("spec/scenarios/unidirectional.json")).unwrap(),
    )
    .unwrap();
    fixture["scenarios"][0]["left"]["entries"][0]["modified_time_subsec_nanos"] =
        serde_json::json!(750_000_000);
    assert!(validator.is_valid(&fixture));
    fixture["scenarios"][0]["left"]["entries"][0]["modified_time_subsec_nanos"] =
        serde_json::json!(1_000_000_000);
    assert!(!validator.is_valid(&fixture));
}
#[test]
fn shared_contracts_validate_and_active_scenarios_match() {
    let root = std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join(ROOT);
    let schema: serde_json::Value = serde_json::from_slice(
        &std::fs::read(root.join("spec/schemas/scenario-v1.schema.json")).unwrap(),
    )
    .unwrap();
    let validator = jsonschema::validator_for(&schema).unwrap();
    let mut active = 0;
    let mut planned = 0;
    for file in ["unidirectional.json", "bidirectional.json"] {
        let bytes = std::fs::read(root.join("spec/scenarios").join(file)).unwrap();
        let value: serde_json::Value = serde_json::from_slice(&bytes).unwrap();
        let errors: Vec<_> = validator
            .iter_errors(&value)
            .map(|error| error.to_string())
            .collect();
        assert!(errors.is_empty(), "{file}: {errors:?}");
        let suite: Suite = serde_json::from_slice(&bytes).unwrap();
        assert_eq!(suite.version, 1);
        for scenario in suite.scenarios {
            if scenario.stage == "planned" {
                planned += 1;
                continue;
            }
            active += 1;
            let result = plan(
                &scenario.left,
                &scenario.right,
                scenario.baseline.as_ref(),
                scenario.mode,
            );
            assert_eq!(result, scenario.expected, "{}", scenario.name);
        }
    }
    assert_eq!(active, 3);
    assert_eq!(
        planned, 2,
        "Bidirectional cases remain planned until task 8"
    );
}
