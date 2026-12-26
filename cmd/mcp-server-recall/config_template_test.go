package main

import (
	"fmt"
	"testing"

	"gopkg.in/yaml.v3"
)

// A34, A15 (0018-MADR-serve-http-endpoints-on-api.md): the configure
// template parses, carries apiallowmemories: false, and spells the internal
// list's key safeToolsInternal.
func TestConfigTemplateAPIAllowMemories(t *testing.T) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(fmt.Sprintf(FullConfigTemplate, "")), &doc); err != nil {
		t.Fatalf("A34 template does not parse as YAML: %v", err)
	}
	value, ok := doc["apiallowmemories"]
	if !ok {
		t.Fatal("A34 template has no apiallowmemories key")
	}
	if value != false {
		t.Errorf("A34 template apiallowmemories = %v, want false", value)
	}
	if _, ok := doc["safeToolsInternal"]; !ok {
		t.Error("A34 template has no safeToolsInternal key")
	}
	if _, ok := doc["safetools_internal"]; ok {
		t.Error("A34 template still spells the internal list's key safetools_internal")
	}
}
