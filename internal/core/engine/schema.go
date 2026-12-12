package engine

import (
	"encoding/json/v2"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/zhimoe/goru/internal/protocol"
)

func SchemaText(schema any) string {
	if schema == nil {
		return ""
	}
	if raw, ok := schema.(string); ok {
		return raw
	}
	return protocol.MarshalJSONString(schema)
}
func ResolveSchema(raw string) (*jsonschema.Resolved, error) {
	if raw == "" {
		return nil, nil
	}
	var def jsonschema.Schema
	if err := json.Unmarshal([]byte(raw), &def); err != nil {
		return nil, fmt.Errorf("parse output schema: %w", err)
	}
	return def.Resolve(nil)
}
func validateOutput(schema *jsonschema.Resolved, text string) error {
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return fmt.Errorf("invalid JSON output: %w", err)
	}
	if err := schema.Validate(value); err != nil {
		return fmt.Errorf("output failed JSON schema validation: %w", err)
	}
	return nil
}
