package managementmcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"slices"
	"testing"

	"datascope-server/internal/catalog"
)

func TestEveryManagementOperationHasASchema(t *testing.T) {
	all, err := describe(describeInput{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[describeInput]bool{}
	for _, info := range all {
		key := describeInput{info.Tool, info.Resource, info.Action}
		if seen[key] || info.ArgsSchema != nil {
			t.Fatalf("ambiguous or expanded list entry: %+v", info)
		}
		seen[key] = true
		full, err := describe(key)
		if err != nil || len(full) != 1 {
			t.Fatalf("%+v: %v", key, err)
		}
		s := full[0].ArgsSchema
		if s == nil || !slices.Contains(s.Required, "resourceType") || *s.Properties["resourceType"].Const != key.Resource {
			t.Fatalf("invalid args schema for %+v", key)
		}
		if _, err := s.Resolve(nil); err != nil {
			t.Fatalf("%+v: %v", key, err)
		}
	}
	for tool, ops := range operations {
		for _, op := range ops {
			if !seen[describeInput{tool, op.resource, op.action}] {
				t.Fatalf("missing %s %s.%s", tool, op.resource, op.action)
			}
		}
	}
}

func TestImportFileValidation(t *testing.T) {
	args := map[string]json.RawMessage{"name": json.RawMessage(`"Imported"`), "format": json.RawMessage(`"csv"`)}
	for _, data := range []string{"", "%%%", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{'a'}, catalog.MaxImportFileBytes+1))} {
		args["content_base64"], _ = json.Marshal(data)
		if _, err := decodeFileImport(args); err == nil {
			t.Fatal("empty, malformed or oversized file accepted")
		}
	}
}
