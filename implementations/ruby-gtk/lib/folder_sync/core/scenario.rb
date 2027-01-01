# frozen_string_literal: true

require "json"

module FolderSync
  # Loads the shared scenario-v1 JSON fixtures into our model classes.
  module Scenario
    Suite = Struct.new(:version, :scenarios, keyword_init: true)
    Case = Struct.new(:name, :stage, :mode, :left, :right, :baseline, :expected, keyword_init: true)

    module_function

    def load_file(path)
      raw = JSON.parse(File.read(path, encoding: "UTF-8"))
      load_hash(raw, path)
    end

    def load_hash(raw, source = "<memory>")
      raise SerializationError, "#{source}: root must be an object" unless raw.is_a?(Hash)

      version = raw.fetch("version")
      raise Unsupported, "#{source}: unsupported scenario version #{version.inspect}" unless version == 1

      list = raw.fetch("scenarios")
      raise SerializationError, "#{source}: scenarios must be an array" unless list.is_a?(Array)

      scenarios = list.map do |scenario|
        raise SerializationError, "#{source}: scenario must be an object" unless scenario.is_a?(Hash)

        mode = scenario.fetch("mode").to_s
        unless %w[one_way two_way].include?(mode)
          raise SerializationError, "#{source}: unknown mode #{mode.inspect}"
        end

        baseline = scenario["baseline"]
        Case.new(
          name: scenario.fetch("name"),
          stage: scenario.fetch("stage"),
          mode: mode.to_sym,
          left: Snapshot.from_h(scenario.fetch("left")),
          right: Snapshot.from_h(scenario.fetch("right")),
          baseline: baseline.nil? ? nil : Baseline.from_h(baseline),
          expected: SyncPlan.from_h(scenario.fetch("expected"))
        )
      rescue KeyError => e
        raise SerializationError, "#{source}: missing scenario field: #{e.message}"
      end

      Suite.new(version: version, scenarios: scenarios)
    rescue JSON::ParserError => e
      raise SerializationError, "#{source}: invalid JSON: #{e.message}"
    end
  end
end
