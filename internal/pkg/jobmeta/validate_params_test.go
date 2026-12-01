package jobmeta

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestValidateParams(t *testing.T) {
	t.Parallel()
	schema := json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer","minimum":1},"name":{"type":"string"}},"required":["limit"],"additionalProperties":false}`)

	if err := ValidateParams(nil, json.RawMessage(`{"x":1}`)); err != nil {
		t.Fatalf("nil schema should skip: %v", err)
	}
	if err := ValidateParams(schema, nil); err == nil {
		t.Fatal("empty params should fail required")
	}
	if err := ValidateParams(schema, json.RawMessage(`{"limit":10}`)); err != nil {
		t.Fatalf("valid: %v", err)
	}
	if err := ValidateParams(schema, json.RawMessage(`{"limit":0}`)); err == nil || !errors.Is(err, ErrParamsInvalid) {
		t.Fatalf("min: %v", err)
	}
	if err := ValidateParams(schema, json.RawMessage(`{"limit":1,"extra":true}`)); err == nil {
		t.Fatal("additionalProperties should fail")
	}
	if err := ValidateParamsMap(map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}}, json.RawMessage(`{"ok":true}`)); err != nil {
		t.Fatalf("map schema: %v", err)
	}
}
