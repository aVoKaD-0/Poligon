package platform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poligon/platform/contracts"
)

// Every operation of contract 2.2 must reach a handler with its documented method.
func TestEveryContractOperationIsRouted(t *testing.T) {
	f := newV2(t)
	f.t = nil // the point here is routing, not the answer
	parameter := regexp.MustCompile(`\{[a-z_]+\}`)
	if len(operations) != 118 {
		t.Fatal("operations in the contract:", len(operations))
	}
	for _, op := range operations {
		if strings.HasSuffix(op.path, "/me") && op.method == "DELETE" || strings.HasSuffix(op.path, "/logout") || strings.HasSuffix(op.path, "/auth/login") {
			continue // covered by the account tests; here they would end the session
		}
		path := parameter.ReplaceAllStringFunc(op.path, func(name string) string {
			if name == "{project_id}" {
				return f.p
			}
			return ID()
		})
		w := f.request(op.method, path, nil, nil)
		if w.Code == 405 || (w.Code == 404 && !json.Valid(w.Body.Bytes())) {
			t.Errorf("%s %s: HTTP %d %s", op.method, op.path, w.Code, w.Body)
		}
	}
}

func TestContractExamplesMatchSchemas(t *testing.T) {
	files, e := filepath.Glob("../../contracts/fixtures/v22/*.json")
	if e != nil || len(files) == 0 {
		t.Fatal("no examples", e)
	}
	checked := 0
	b, _ := contracts.Files.ReadFile("openapi/platform.v2.json")
	components := sub(sub(obj(b), "components"), "schemas")
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		if components[name] == nil {
			continue
		}
		raw, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if e = validateComponent(name, obj(raw)); e != nil {
			t.Errorf("%s: %v", name, e.(*APIError).Details)
		}
		checked++
	}
	if checked < 14 {
		t.Fatal("examples checked:", checked)
	}
}
