package api

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// openapi.yaml is the API's public spec at the release this package was
// written for. These tests hold the hand-written client to it: every path,
// parameter and field the client uses is the spec's.

type spec struct {
	Servers []struct {
		URL string `yaml:"url"`
	} `yaml:"servers"`
	Paths map[string]map[string]struct {
		OperationID string                `yaml:"operationId"`
		Security    []map[string][]string `yaml:"security"`
		Parameters  []struct {
			Name string `yaml:"name"`
			In   string `yaml:"in"`
		} `yaml:"parameters"`
		Responses map[string]struct {
			Content map[string]struct {
				Schema struct {
					Ref string `yaml:"$ref"`
				} `yaml:"schema"`
			} `yaml:"content"`
		} `yaml:"responses"`
	} `yaml:"paths"`
	Components struct {
		Schemas map[string]struct {
			Required   []string `yaml:"required"`
			Properties map[string]struct {
				Ref   string `yaml:"$ref"`
				Items struct {
					Ref string `yaml:"$ref"`
				} `yaml:"items"`
			} `yaml:"properties"`
		} `yaml:"schemas"`
		SecuritySchemes map[string]struct {
			Type   string `yaml:"type"`
			Scheme string `yaml:"scheme"`
		} `yaml:"securitySchemes"`
	} `yaml:"components"`
}

func readSpec(t *testing.T) spec {
	t.Helper()
	data, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var s spec
	if err := yaml.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}

	return s
}

// jsonFields lists the JSON names a struct decodes.
func jsonFields(value any) []string {
	var names []string
	typ := reflect.TypeOf(value)
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		names = append(names, name)
	}

	return names
}

func TestTheDefaultOriginIsTheSpecsProduction(t *testing.T) {
	s := readSpec(t)

	if len(s.Servers) == 0 || s.Servers[0].URL != DefaultBaseURL {
		t.Fatalf("the spec's first server is %v, the client's default %s", s.Servers, DefaultBaseURL)
	}
}

func TestAKeyIsABearerTokenInTheSpec(t *testing.T) {
	s := readSpec(t)

	scheme, ok := s.Components.SecuritySchemes["apiKey"]
	if !ok || scheme.Type != "http" || scheme.Scheme != "bearer" {
		t.Fatalf("the spec's apiKey scheme is %+v, and the client sends Authorization: Bearer", scheme)
	}
}

func TestWorkflowsIsTheSpecsOperation(t *testing.T) {
	s := readSpec(t)

	operation, ok := s.Paths["/v1/workflows"]["get"]
	if !ok {
		t.Fatal("the spec has no GET /v1/workflows")
	}
	if !slices.ContainsFunc(operation.Security, func(scheme map[string][]string) bool { _, ok := scheme["apiKey"]; return ok }) {
		t.Errorf("GET /v1/workflows does not take a key: %v", operation.Security)
	}
	for _, name := range []string{"limit", "startingAfter"} {
		if !slices.ContainsFunc(operation.Parameters, func(p struct {
			Name string `yaml:"name"`
			In   string `yaml:"in"`
		}) bool {
			return p.Name == name && p.In == "query"
		}) {
			t.Errorf("GET /v1/workflows has no query parameter %s", name)
		}
	}
	if got := operation.Responses["200"].Content["application/json"].Schema.Ref; got != "#/components/schemas/WorkflowList" {
		t.Fatalf("GET /v1/workflows answers %s, and the client reads a WorkflowList", got)
	}

	list := s.Components.Schemas["WorkflowList"]
	for _, field := range jsonFields(workflowList{}) {
		if _, ok := list.Properties[field]; !ok || !slices.Contains(list.Required, field) {
			t.Errorf("WorkflowList.%s is not a required field of the spec's", field)
		}
	}
	if got := list.Properties["data"].Items.Ref; got != "#/components/schemas/Workflow" {
		t.Fatalf("WorkflowList.data holds %s", got)
	}
	workflow := s.Components.Schemas["Workflow"]
	for _, field := range jsonFields(Workflow{}) {
		if _, ok := workflow.Properties[field]; !ok || !slices.Contains(workflow.Required, field) {
			t.Errorf("Workflow.%s is not a required field of the spec's", field)
		}
	}
}

func TestAProblemIsTheSpecs(t *testing.T) {
	s := readSpec(t)

	schema := s.Components.Schemas["Problem"]
	for _, field := range jsonFields(problem{}) {
		if _, ok := schema.Properties[field]; !ok {
			t.Errorf("Problem.%s is not a field of the spec's", field)
		}
	}
	// What the client tells a problem by must always be there.
	if !slices.Contains(schema.Required, "code") {
		t.Errorf("Problem.code is not required by the spec: %v", schema.Required)
	}
}
