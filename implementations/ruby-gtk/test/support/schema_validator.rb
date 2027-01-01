# frozen_string_literal: true

# Minimal JSON Schema draft 2020-12 subset validator for the keywords used by
# spec/schemas/scenario-v1.schema.json. It reads the shared schema file directly
# so the tests validate scenarios against the real contract without new gems.
module TestSupport
  class SchemaValidator
    def initialize(schema)
      @root = schema
    end

    def errors_for(value)
      validate(value, @root, "$")
    end

    def valid?(value)
      errors_for(value).empty?
    end

    private

    def resolve_ref(ref)
      raise ArgumentError, "only local refs supported: #{ref}" unless ref.start_with?("#/")

      ref[2..].split("/").reduce(@root) { |node, part| node.fetch(part) }
    end

    def validate(value, schema, path)
      return validate(value, resolve_ref(schema["$ref"]), path) if schema.key?("$ref")

      if schema.key?("oneOf")
        matches = schema["oneOf"].count { |sub| validate(value, sub, path).empty? }
        return ["#{path}: expected exactly one oneOf match, got #{matches}"] unless matches == 1

        return []
      end

      errors = []
      if schema.key?("type")
        types = Array(schema["type"])
        unless types.any? { |type| type_matches?(value, type) }
          return errors << "#{path}: expected type #{types.join("|")}, got #{type_name(value)}"
        end
      end

      if schema.key?("const") && value != schema["const"]
        errors << "#{path}: expected const #{schema["const"].inspect}, got #{value.inspect}"
      end
      if schema.key?("enum") && !schema["enum"].include?(value)
        errors << "#{path}: value #{value.inspect} not in enum"
      end

      if value.is_a?(String)
        if schema.key?("minLength") && value.length < schema["minLength"]
          errors << "#{path}: shorter than minLength #{schema["minLength"]}"
        end
        if schema.key?("pattern")
          pattern = Regexp.new("\\A(?:#{schema["pattern"]})\\z")
          errors << "#{path}: does not match pattern #{schema["pattern"]}" unless pattern.match?(value)
        end
      end

      if value.is_a?(Integer)
        if schema.key?("minimum") && value < schema["minimum"]
          errors << "#{path}: #{value} is below minimum #{schema["minimum"]}"
        end
        if schema.key?("maximum") && value > schema["maximum"]
          errors << "#{path}: #{value} is above maximum #{schema["maximum"]}"
        end
      end

      if value.is_a?(Hash)
        Array(schema["required"]).each do |key|
          errors << "#{path}: missing required property #{key}" unless value.key?(key)
        end
        properties = schema["properties"] || {}
        value.each do |key, child|
          if properties.key?(key)
            errors.concat(validate(child, properties[key], "#{path}.#{key}"))
          elsif schema["additionalProperties"] == false
            errors << "#{path}: unexpected property #{key}"
          end
        end
      end

      if value.is_a?(Array) && schema.key?("items")
        value.each_with_index do |item, index|
          errors.concat(validate(item, schema["items"], "#{path}[#{index}]"))
        end
      end

      errors
    end

    def type_matches?(value, type)
      case type
      when "object" then value.is_a?(Hash)
      when "array" then value.is_a?(Array)
      when "string" then value.is_a?(String)
      when "integer" then value.is_a?(Integer)
      when "null" then value.nil?
      when "boolean" then value == true || value == false
      when "number" then value.is_a?(Numeric)
      else false
      end
    end

    def type_name(value)
      case value
      when Hash then "object"
      when Array then "array"
      when String then "string"
      when Integer then "integer"
      when NilClass then "null"
      when TrueClass, FalseClass then "boolean"
      else value.class.name
      end
    end
  end
end
