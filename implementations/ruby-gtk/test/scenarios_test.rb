# frozen_string_literal: true

require_relative "test_helper"
require_relative "support/schema_validator"

class ScenariosTest < Minitest::Test
  def setup
    @schema_path = File.join(TestSupport::SPEC_ROOT, "schemas", "scenario-v1.schema.json")
    @schema = JSON.parse(File.read(@schema_path, encoding: "UTF-8"))
    @validator = TestSupport::SchemaValidator.new(@schema)
  end

  def load_fixture(name)
    JSON.parse(File.read(File.join(TestSupport::SPEC_ROOT, "scenarios", name), encoding: "UTF-8"))
  end

  def test_schema_rejects_timestamp_outside_contract
    fixture = load_fixture("unidirectional.json")
    fixture["scenarios"][0]["left"]["entries"][0]["modified_time"] = 9_223_372_036_854_775_808
    refute @validator.valid?(fixture)
  end

  def test_schema_accepts_precise_fraction_and_rejects_out_of_range
    fixture = load_fixture("unidirectional.json")
    entry = fixture["scenarios"][0]["left"]["entries"][0]
    entry["modified_time_subsec_nanos"] = 750_000_000
    assert @validator.valid?(fixture), @validator.errors_for(fixture).inspect
    entry["modified_time_subsec_nanos"] = 1_000_000_000
    refute @validator.valid?(fixture)
  end

  def test_schema_rejects_unknown_property_and_uppercase_hash
    fixture = load_fixture("unidirectional.json")
    fixture["scenarios"][0]["unexpected"] = true
    refute @validator.valid?(fixture)
    fixture = load_fixture("unidirectional.json")
    fixture["scenarios"][0]["left"]["entries"][0]["sha256"] = "A" * 64
    refute @validator.valid?(fixture)
  end

  def test_shared_contracts_validate_and_active_scenarios_match
    active = 0
    planned = 0
    %w[unidirectional.json bidirectional.json].each do |name|
      raw = load_fixture(name)
      errors = @validator.errors_for(raw)
      assert_empty errors, "#{name}: #{errors.inspect}"
      suite = FolderSync::Scenario.load_file(
        File.join(TestSupport::SPEC_ROOT, "scenarios", name)
      )
      assert_equal 1, suite.version
      suite.scenarios.each do |scenario|
        if scenario.stage == "planned"
          planned += 1
          next
        end
        active += 1
        result = FolderSync::Planner.plan(
          scenario.left,
          scenario.right,
          baseline: scenario.baseline,
          mode: scenario.mode
        )
        assert_equal scenario.expected, result, scenario.name
      end
    end
    assert_equal 3, active
    assert_equal 2, planned, "Bidirectional cases remain planned until bidirectional support exists"
  end

  def test_planned_two_way_scenarios_are_explicitly_blocked
    suite = FolderSync::Scenario.load_file(
      File.join(TestSupport::SPEC_ROOT, "scenarios", "bidirectional.json")
    )
    suite.scenarios.each do |scenario|
      assert_equal :two_way, scenario.mode
      result = FolderSync::Planner.plan(
        scenario.left,
        scenario.right,
        baseline: scenario.baseline,
        mode: scenario.mode
      )
      refute_empty result.issues, scenario.name
      assert_empty result.operations, scenario.name
      assert_equal 0, result.transfer_bytes, scenario.name
    end
  end
end
