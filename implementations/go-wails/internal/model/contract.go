package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strings"
)

// Suite is the JSON contract of spec/scenarios/*.json (schema scenario-v1).
type Suite struct {
	Version   uint32     `json:"version"`
	Scenarios []Scenario `json:"scenarios"`
}

// Scenario is one language-independent planner fixture.
type Scenario struct {
	Name     string    `json:"name"`
	Stage    string    `json:"stage"`
	Mode     SyncMode  `json:"mode"`
	Left     Snapshot  `json:"left"`
	Right    Snapshot  `json:"right"`
	Baseline *Baseline `json:"baseline"`
	Expected SyncPlan  `json:"expected"`
}

var (
	hashPattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	integerFormat = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)
	maxUint64     = new(big.Int).SetUint64(^uint64(0))
	minInt64      = big.NewInt(-9223372036854775808)
	maxInt64      = big.NewInt(9223372036854775807)
	maxNanos      = big.NewInt(999999999)
	bigZero       = big.NewInt(0)
	bigOne        = big.NewInt(1)
)

// ParseSuite validates data against the scenario-v1 contract and decodes it strictly.
func ParseSuite(data []byte) (*Suite, error) {
	if err := ValidateSuiteJSON(data); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var suite Suite
	if err := dec.Decode(&suite); err != nil {
		return nil, fmt.Errorf("decode scenario suite: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return nil, err
	}
	return &suite, nil
}

// ValidateSuiteJSON validates the JSON structure and value ranges of scenario-v1.
// It mirrors the shared JSON Schema: required properties, no additional properties,
// enums, hash format and integer boundaries.
func ValidateSuiteJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return err
	}
	return validateSuiteValue(root)
}

func ensureEOF(dec *json.Decoder) error {
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON data")
		}
		return fmt.Errorf("unexpected trailing JSON data: %w", err)
	}
	return nil
}

func asObject(value any, path string, required, allowed []string) (map[string]any, error) {
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: expected object", path)
	}
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		allowedSet[key] = struct{}{}
	}
	for key := range obj {
		if _, ok := allowedSet[key]; !ok {
			return nil, fmt.Errorf("%s: unexpected property %q", path, key)
		}
	}
	for _, key := range required {
		if _, ok := obj[key]; !ok {
			return nil, fmt.Errorf("%s: missing required property %q", path, key)
		}
	}
	return obj, nil
}

func asArray(value any, path string) ([]any, error) {
	arr, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("%s: expected array", path)
	}
	return arr, nil
}

func checkString(value any, path string, minLen int) (string, error) {
	str, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s: expected string", path)
	}
	if len([]rune(str)) < minLen {
		return "", fmt.Errorf("%s: string shorter than %d", path, minLen)
	}
	return str, nil
}

func checkEnum(value any, path string, allowed ...string) error {
	str, ok := value.(string)
	if !ok {
		return fmt.Errorf("%s: expected string enum", path)
	}
	for _, candidate := range allowed {
		if str == candidate {
			return nil
		}
	}
	return fmt.Errorf("%s: invalid value %q", path, str)
}

func checkInteger(value any, path string, min, max *big.Int) error {
	num, ok := value.(json.Number)
	if !ok {
		return fmt.Errorf("%s: expected integer", path)
	}
	text := num.String()
	if !integerFormat.MatchString(text) {
		return fmt.Errorf("%s: expected integer, got %q", path, text)
	}
	n, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return fmt.Errorf("%s: invalid integer %q", path, text)
	}
	if n.Cmp(min) < 0 || n.Cmp(max) > 0 {
		return fmt.Errorf("%s: integer out of range", path)
	}
	return nil
}

func checkSHA256OrNull(value any, path string) error {
	if value == nil {
		return nil
	}
	str, ok := value.(string)
	if !ok || !hashPattern.MatchString(str) {
		return fmt.Errorf("%s: expected null or 64 lowercase hex characters", path)
	}
	return nil
}

func validateSuiteValue(value any) error {
	root, err := asObject(value, "$", []string{"version", "scenarios"}, []string{"version", "scenarios"})
	if err != nil {
		return err
	}
	if err := checkInteger(root["version"], "$.version", bigOne, bigOne); err != nil {
		return err
	}
	scenarios, err := asArray(root["scenarios"], "$.scenarios")
	if err != nil {
		return err
	}
	for i, rawScenario := range scenarios {
		if err := validateScenario(rawScenario, fmt.Sprintf("$.scenarios[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

func validateScenario(value any, path string) error {
	keys := []string{"name", "stage", "mode", "left", "right", "baseline", "expected"}
	obj, err := asObject(value, path, keys, keys)
	if err != nil {
		return err
	}
	if _, err := checkString(obj["name"], path+".name", 1); err != nil {
		return err
	}
	if err := checkEnum(obj["stage"], path+".stage", "active", "planned"); err != nil {
		return err
	}
	if err := checkEnum(obj["mode"], path+".mode", "one_way", "two_way"); err != nil {
		return err
	}
	if err := validateSnapshot(obj["left"], path+".left"); err != nil {
		return err
	}
	if err := validateSnapshot(obj["right"], path+".right"); err != nil {
		return err
	}
	if err := validateBaseline(obj["baseline"], path+".baseline"); err != nil {
		return err
	}
	return validatePlan(obj["expected"], path+".expected")
}

func validateSnapshot(value any, path string) error {
	keys := []string{"entries", "issues"}
	obj, err := asObject(value, path, keys, keys)
	if err != nil {
		return err
	}
	entries, err := asArray(obj["entries"], path+".entries")
	if err != nil {
		return err
	}
	for i, rawEntry := range entries {
		entryPath := fmt.Sprintf("%s.entries[%d]", path, i)
		required := []string{"relative_path", "kind", "size_bytes", "modified_time", "sha256"}
		allowed := append(append([]string{}, required...), "modified_time_subsec_nanos")
		entry, err := asObject(rawEntry, entryPath, required, allowed)
		if err != nil {
			return err
		}
		if _, err := checkString(entry["relative_path"], entryPath+".relative_path", 1); err != nil {
			return err
		}
		if err := checkEnum(entry["kind"], entryPath+".kind", "file", "directory"); err != nil {
			return err
		}
		if err := checkInteger(entry["size_bytes"], entryPath+".size_bytes", bigZero, maxUint64); err != nil {
			return err
		}
		if err := checkInteger(entry["modified_time"], entryPath+".modified_time", minInt64, maxInt64); err != nil {
			return err
		}
		if rawNanos, ok := entry["modified_time_subsec_nanos"]; ok {
			if err := checkInteger(rawNanos, entryPath+".modified_time_subsec_nanos", bigZero, maxNanos); err != nil {
				return err
			}
		}
		if err := checkSHA256OrNull(entry["sha256"], entryPath+".sha256"); err != nil {
			return err
		}
	}
	issues, err := asArray(obj["issues"], path+".issues")
	if err != nil {
		return err
	}
	for i, rawIssue := range issues {
		issuePath := fmt.Sprintf("%s.issues[%d]", path, i)
		issueKeys := []string{"relative_path", "reason"}
		issue, err := asObject(rawIssue, issuePath, issueKeys, issueKeys)
		if err != nil {
			return err
		}
		if issue["relative_path"] != nil {
			if _, err := checkString(issue["relative_path"], issuePath+".relative_path", 0); err != nil {
				return err
			}
		}
		if _, err := checkString(issue["reason"], issuePath+".reason", 0); err != nil {
			return err
		}
	}
	return nil
}

func validateBaseline(value any, path string) error {
	if value == nil {
		return nil
	}
	keys := []string{"hashes"}
	obj, err := asObject(value, path, keys, keys)
	if err != nil {
		return err
	}
	hashes, ok := obj["hashes"].(map[string]any)
	if !ok {
		return fmt.Errorf("%s.hashes: expected object", path)
	}
	for key, rawHash := range hashes {
		if err := checkSHA256OrNull(rawHash, fmt.Sprintf("%s.hashes[%q]", path, key)); err != nil {
			return err
		}
	}
	return nil
}

func validatePlan(value any, path string) error {
	keys := []string{"operations", "issues", "transfer_bytes"}
	obj, err := asObject(value, path, keys, keys)
	if err != nil {
		return err
	}
	operations, err := asArray(obj["operations"], path+".operations")
	if err != nil {
		return err
	}
	for i, rawOperation := range operations {
		opPath := fmt.Sprintf("%s.operations[%d]", path, i)
		opKeys := []string{"relative_path", "kind", "direction", "bytes"}
		op, err := asObject(rawOperation, opPath, opKeys, opKeys)
		if err != nil {
			return err
		}
		if _, err := checkString(op["relative_path"], opPath+".relative_path", 0); err != nil {
			return err
		}
		if err := checkEnum(op["kind"], opPath+".kind",
			"copy_new", "replace", "create_directory", "unchanged", "conflict", "pending_absence"); err != nil {
			return err
		}
		if op["direction"] != nil {
			if err := checkEnum(op["direction"], opPath+".direction", "left_to_right", "right_to_left"); err != nil {
				return err
			}
		}
		if err := checkInteger(op["bytes"], opPath+".bytes", bigZero, maxUint64); err != nil {
			return err
		}
	}
	issues, err := asArray(obj["issues"], path+".issues")
	if err != nil {
		return err
	}
	for i, rawIssue := range issues {
		issuePath := fmt.Sprintf("%s.issues[%d]", path, i)
		issueKeys := []string{"relative_path", "reason"}
		issue, err := asObject(rawIssue, issuePath, issueKeys, issueKeys)
		if err != nil {
			return err
		}
		if issue["relative_path"] != nil {
			if _, err := checkString(issue["relative_path"], issuePath+".relative_path", 0); err != nil {
				return err
			}
		}
		if _, err := checkString(issue["reason"], issuePath+".reason", 0); err != nil {
			return err
		}
	}
	return checkInteger(obj["transfer_bytes"], path+".transfer_bytes", bigZero, maxUint64)
}

// ValidatePlan validates a plan against the plan portion of scenario-v1.
// It is used by tests and by tools that consume external plan JSON.
func ValidatePlan(plan SyncPlan) error {
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	return validatePlan(raw, "$.plan")
}

// IsHash reports whether value matches the lowercase SHA-256 format.
func IsHash(value string) bool {
	return hashPattern.MatchString(value)
}

// TrimSpaceLower is a small helper used for marker comparisons.
func TrimSpaceLower(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
