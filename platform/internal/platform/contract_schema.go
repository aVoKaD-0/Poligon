package platform

import (
	"bytes"
	"errors"
	"strings"
	"sync"

	"github.com/poligon/platform/contracts"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// contractSchemas compiles fragments of the 2.2 OpenAPI document on first use, so
// requests and provider answers are checked against the same file the clients use.
type contractSchemas struct {
	mu       sync.Mutex
	compiler *jsonschema.Compiler
	ready    map[string]*jsonschema.Schema
}

const contractURL = "https://poligon.local/platform.v2.json"

var contract contractSchemas

func (c *contractSchemas) get(pointer string) (*jsonschema.Schema, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.ready[pointer]; s != nil {
		return s, nil
	}
	if c.compiler == nil {
		raw, e := contracts.Files.ReadFile("openapi/platform.v2.json")
		if e != nil {
			return nil, e
		}
		document, e := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if e != nil {
			return nil, e
		}
		compiler := jsonschema.NewCompiler()
		compiler.DefaultDraft(jsonschema.Draft2020)
		compiler.AssertFormat()
		if e = compiler.AddResource(contractURL, document); e != nil {
			return nil, e
		}
		c.compiler, c.ready = compiler, map[string]*jsonschema.Schema{}
	}
	s, e := c.compiler.Compile(contractURL + "#" + pointer)
	if e == nil {
		c.ready[pointer] = s
	}
	return s, e
}

func invalidAt(path, code, msg string) error {
	return &APIError{422, "VALIDATION_ERROR", msg, Object{"path": path, "code": code}}
}

// validateContract checks a value against a JSON pointer in the OpenAPI document and
// reports the deepest failing path.
func validateContract(pointer string, value any) error {
	s, e := contract.get(pointer)
	if e != nil {
		return e
	}
	normalized, e := jsonschema.UnmarshalJSON(bytes.NewReader(encode(value)))
	if e != nil {
		return e
	}
	e = s.Validate(normalized)
	var failure *jsonschema.ValidationError
	if !errors.As(e, &failure) {
		return e
	}
	for len(failure.Causes) > 0 {
		deepest := failure.Causes[0]
		for _, cause := range failure.Causes {
			if len(cause.InstanceLocation) > len(deepest.InstanceLocation) {
				deepest = cause
			}
		}
		failure = deepest
	}
	return invalidAt("/"+strings.Join(failure.InstanceLocation, "/"), "SCHEMA", failure.ErrorKind.LocalizedString(message.NewPrinter(language.English)))
}

func validateComponent(name string, value any) error {
	return validateContract("/components/schemas/"+name, value)
}

// requestPointer addresses the request schema of an operation in the OpenAPI document.
func requestPointer(method, path string) string {
	path = strings.NewReplacer("~", "~0", "/", "~1").Replace(path)
	path = strings.NewReplacer("{", "%7B", "}", "%7D").Replace(path)
	return "/paths/" + path + "/" + strings.ToLower(method) + "/requestBody/content/application~1json/schema"
}
