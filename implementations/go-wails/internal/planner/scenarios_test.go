package planner

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"folder-sync-lab/go-wails/internal/model"
)

func specDir(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..", "..", "..", "spec")
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("shared spec directory not found at %s: %v", root, err)
	}
	return root
}

func TestSharedScenariosValidateAndMatchActiveCases(t *testing.T) {
	spec := specDir(t)
	active, planned := 0, 0
	for _, name := range []string{"unidirectional.json", "bidirectional.json"} {
		path := filepath.Join(spec, "scenarios", name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if err := model.ValidateSuiteJSON(data); err != nil {
			t.Fatalf("%s does not satisfy scenario-v1 contract: %v", name, err)
		}
		suite, err := model.ParseSuite(data)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		if suite.Version != 1 {
			t.Fatalf("%s: version=%d", name, suite.Version)
		}
		for _, scenario := range suite.Scenarios {
			if scenario.Stage == "planned" {
				planned++
				// Planned two-way scenarios must be blocked explicitly, never silently matched.
				result := Plan(scenario.Left, scenario.Right, scenario.Baseline, scenario.Mode)
				if len(result.Issues) == 0 || len(result.Operations) != 0 {
					t.Errorf("%s/%s: two-way scenario must be blocked", name, scenario.Name)
				}
				if reflect.DeepEqual(result, scenario.Expected) {
					t.Errorf("%s/%s: unexpected two-way match", name, scenario.Name)
				}
				continue
			}
			active++
			result := Plan(scenario.Left, scenario.Right, scenario.Baseline, scenario.Mode)
			if !reflect.DeepEqual(result, scenario.Expected) {
				t.Errorf("%s/%s mismatch:\n got: %+v\nwant: %+v", name, scenario.Name, result, scenario.Expected)
			}
			if err := model.ValidatePlan(result); err != nil {
				t.Errorf("%s/%s: result plan invalid: %v", name, scenario.Name, err)
			}
		}
	}
	if active != 3 {
		t.Fatalf("expected 3 active scenarios, got %d", active)
	}
	if planned != 2 {
		t.Fatalf("expected 2 planned scenarios (two-way not implemented), got %d", planned)
	}
}

func mutateSuite(t *testing.T, mutate func(root map[string]any)) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(specDir(t), "scenarios", "unidirectional.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	mutate(root)
	out, err := json.Marshal(root)
	if err != nil {
		t.Fatalf("encode mutated fixture: %v", err)
	}
	return out
}

func firstScenario(root map[string]any) map[string]any {
	return root["scenarios"].([]any)[0].(map[string]any)
}

func firstEntry(scenario map[string]any, side string) map[string]any {
	return scenario[side].(map[string]any)["entries"].([]any)[0].(map[string]any)
}

func TestScenarioValidatorAcceptsPreciseFractionAndRejectsOutOfRange(t *testing.T) {
	valid := mutateSuite(t, func(root map[string]any) {
		firstEntry(firstScenario(root), "left")["modified_time_subsec_nanos"] = json.Number("750000000")
	})
	if err := model.ValidateSuiteJSON(valid); err != nil {
		t.Fatalf("750ms fraction should be valid: %v", err)
	}
	invalid := mutateSuite(t, func(root map[string]any) {
		firstEntry(firstScenario(root), "left")["modified_time_subsec_nanos"] = json.Number("1000000000")
	})
	if err := model.ValidateSuiteJSON(invalid); err == nil {
		t.Fatal("1e9 nanoseconds should be rejected by the schema")
	}
}

func TestScenarioValidatorRejectsStructuralViolations(t *testing.T) {
	cases := map[string]func(root map[string]any){
		"timestamp outside int64": func(root map[string]any) {
			firstEntry(firstScenario(root), "left")["modified_time"] = json.Number("9223372036854775808")
		},
		"negative size": func(root map[string]any) {
			firstEntry(firstScenario(root), "left")["size_bytes"] = json.Number("-1")
		},
		"size above uint64": func(root map[string]any) {
			firstEntry(firstScenario(root), "left")["size_bytes"] = json.Number("18446744073709551616")
		},
		"uppercase hash": func(root map[string]any) {
			firstEntry(firstScenario(root), "left")["sha256"] = strings.Repeat("A", 64)
		},
		"short hash": func(root map[string]any) {
			firstEntry(firstScenario(root), "left")["sha256"] = "abc"
		},
		"missing sha256": func(root map[string]any) {
			delete(firstEntry(firstScenario(root), "left"), "sha256")
		},
		"unknown entry property": func(root map[string]any) {
			firstEntry(firstScenario(root), "left")["extra"] = true
		},
		"unknown scenario property": func(root map[string]any) {
			firstScenario(root)["extra"] = 1
		},
		"bad mode": func(root map[string]any) {
			firstScenario(root)["mode"] = "mirror"
		},
		"bad stage": func(root map[string]any) {
			firstScenario(root)["stage"] = "done"
		},
		"missing expected": func(root map[string]any) {
			delete(firstScenario(root), "expected")
		},
		"bad operation kind": func(root map[string]any) {
			ops := firstScenario(root)["expected"].(map[string]any)["operations"].([]any)
			ops[0].(map[string]any)["kind"] = "delete"
		},
		"bad direction": func(root map[string]any) {
			ops := firstScenario(root)["expected"].(map[string]any)["operations"].([]any)
			ops[0].(map[string]any)["direction"] = "both"
		},
		"fractional integer": func(root map[string]any) {
			firstEntry(firstScenario(root), "left")["size_bytes"] = json.Number("4.0")
		},
		"wrong version": func(root map[string]any) {
			root["version"] = json.Number("2")
		},
		"unknown root property": func(root map[string]any) {
			root["extra"] = true
		},
	}
	for name, mutate := range cases {
		data := mutateSuite(t, mutate)
		if err := model.ValidateSuiteJSON(data); err == nil {
			t.Errorf("%s: expected schema validation failure", name)
		}
		if _, err := model.ParseSuite(data); err == nil {
			t.Errorf("%s: ParseSuite should fail", name)
		}
	}
	if err := model.ValidateSuiteJSON([]byte(`{"version":1,"scenarios":[]} trailing`)); err == nil {
		t.Error("trailing data should be rejected")
	}
}

func TestScenarioValidatorAcceptsValidNullHashesAndBaselines(t *testing.T) {
	data := mutateSuite(t, func(root map[string]any) {
		scenario := firstScenario(root)
		entry := firstEntry(scenario, "left")
		entry["kind"] = "directory"
		entry["size_bytes"] = json.Number("0")
		entry["sha256"] = nil
		scenario["baseline"] = map[string]any{"hashes": map[string]any{"notes.txt": nil}}
		delete(entry, "modified_time_subsec_nanos")
	})
	if err := model.ValidateSuiteJSON(data); err != nil {
		t.Fatalf("valid directory/null baseline fixture rejected: %v", err)
	}
	if _, err := model.ParseSuite(data); err != nil {
		t.Fatalf("ParseSuite rejected valid fixture: %v", err)
	}
}
