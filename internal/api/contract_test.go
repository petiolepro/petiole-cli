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
		RequestBody struct {
			Content map[string]struct {
				Schema struct {
					Ref string `yaml:"$ref"`
				} `yaml:"schema"`
			} `yaml:"content"`
		} `yaml:"requestBody"`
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
				Ref   string   `yaml:"$ref"`
				Enum  []string `yaml:"enum"`
				Items struct {
					Ref  string   `yaml:"$ref"`
					Enum []string `yaml:"enum"`
				} `yaml:"items"`
				AdditionalProperties struct {
					Ref string `yaml:"$ref"`
				} `yaml:"additionalProperties"`
				MaxItems int `yaml:"maxItems"`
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
		if name == "-" {
			continue
		}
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

type parameter = struct {
	Name string `yaml:"name"`
	In   string `yaml:"in"`
}

// operation is the spec's operation, which takes a key and these
// parameters, and answers status with schema.
func operation(t *testing.T, s spec, method, path string, parameters []parameter, status, schema string) {
	t.Helper()
	op, ok := s.Paths[path][method]
	if !ok {
		t.Fatalf("the spec has no %s %s", method, path)
	}
	if !slices.ContainsFunc(op.Security, func(scheme map[string][]string) bool { _, ok := scheme["apiKey"]; return ok }) {
		t.Errorf("%s %s does not take a key: %v", method, path, op.Security)
	}
	for _, want := range parameters {
		if !slices.Contains(op.Parameters, want) {
			t.Errorf("%s %s has no %s parameter %s", method, path, want.In, want.Name)
		}
	}
	if got := op.Responses[status].Content["application/json"].Schema.Ref; got != "#/components/schemas/"+schema {
		t.Errorf("%s %s answers %s with %s, and the client reads a %s", method, path, status, got, schema)
	}
}

// fields checks that every field value decodes is a required field of the
// spec's schema.
func fields(t *testing.T, s spec, schema string, value any) {
	t.Helper()
	found, ok := s.Components.Schemas[schema]
	if !ok {
		t.Fatalf("the spec has no schema %s", schema)
	}
	for _, field := range jsonFields(value) {
		if _, ok := found.Properties[field]; !ok || !slices.Contains(found.Required, field) {
			t.Errorf("%s.%s is not a required field of the spec's", schema, field)
		}
	}
}

func TestAWorkflowsInputsAreTheSpecs(t *testing.T) {
	s := readSpec(t)

	if got := s.Components.Schemas["Workflow"].Properties["inputs"].Ref; got != "#/components/schemas/WorkflowInputs" {
		t.Fatalf("Workflow.inputs is %s", got)
	}
	// Every input the client reads is the spec's, and required but the
	// pad, which a workflow that needs none leaves out.
	known(t, s, "WorkflowInputs", WorkflowInputs{})
	for _, field := range []string{"mimeTypes", "maxSizeBytes", "requiresCalibrationPad"} {
		if !slices.Contains(s.Components.Schemas["WorkflowInputs"].Required, field) {
			t.Errorf("WorkflowInputs.%s is not required", field)
		}
	}
}

func TestCreateAnalysisIsTheSpecsOperation(t *testing.T) {
	s := readSpec(t)

	operation(t, s, "post", "/v1/analyses", []parameter{{"Idempotency-Key", "header"}}, "202", "AnalysisCreated")
	fields(t, s, "AnalysisCreated", AnalysisCreated{})

	op := s.Paths["/v1/analyses"]["post"]
	if got := op.RequestBody.Content["multipart/form-data"].Schema.Ref; got != "#/components/schemas/CreateAnalysisForm" {
		t.Fatalf("POST /v1/analyses takes multipart/form-data as %q", got)
	}
	form := s.Components.Schemas["CreateAnalysisForm"]
	for _, field := range []string{"image", "workflow", "metadata"} {
		if _, ok := form.Properties[field]; !ok {
			t.Errorf("CreateAnalysisForm has no field %s, which the client sends", field)
		}
	}
	for _, field := range []string{"image", "workflow"} {
		if !slices.Contains(form.Required, field) {
			t.Errorf("CreateAnalysisForm.%s is not required, and the client always sends it", field)
		}
	}
}

func TestTheAnalysesAreReadByTheSpecsOperations(t *testing.T) {
	s := readSpec(t)

	operation(t, s, "get", "/v1/analyses", []parameter{{"workflow", "query"}, {"limit", "query"}, {"startingAfter", "query"}}, "200", "AnalysisList")
	fields(t, s, "AnalysisList", analysisList{})
	if got := s.Components.Schemas["AnalysisList"].Properties["data"].Items.Ref; got != "#/components/schemas/Analysis" {
		t.Fatalf("AnalysisList.data holds %s", got)
	}
	fields(t, s, "Analysis", Analysis{})

	operation(t, s, "get", "/v1/analyses/{id}", []parameter{{"id", "path"}}, "200", "AnalysisDetail")
	fields(t, s, "AnalysisDetail", Analysis{})
	fields(t, s, "Step", Step{})
}

func TestUsageIsTheSpecsOperation(t *testing.T) {
	s := readSpec(t)

	operation(t, s, "get", "/v1/usage", []parameter{{"from", "query"}, {"to", "query"}}, "200", "Usage")
	fields(t, s, "Usage", Usage{})
	if got := s.Components.Schemas["Usage"].Properties["days"].Items.Ref; got != "#/components/schemas/UsageDay" {
		t.Fatalf("Usage.days holds %s", got)
	}
	fields(t, s, "UsageDay", UsageDay{})
}

func TestAResultIsReadAsTheSpecSays(t *testing.T) {
	s := readSpec(t)

	operation(t, s, "get", "/v1/analyses/{id}/result", []parameter{{"id", "path"}}, "200", "AnalysisResult")
	operation(t, s, "get", "/v1/analyses/{id}/result", nil, "202", "AnalysisResult")
	fields(t, s, "AnalysisResult", AnalysisResult{})
	if got := s.Components.Schemas["ResultManifest"].Properties["objects"].Items.Ref; got != "#/components/schemas/ResultObject" {
		t.Fatalf("ResultManifest.objects holds %s", got)
	}
	fields(t, s, "ResultManifest", ResultManifest{})
	fields(t, s, "ResultObject", ResultObject{})
}

// The leaf's properties the command reads are those of the registry's
// leaf in the spec's own example: its own, and the templates it includes.
func TestTheLeafsPropertiesAreTheRegistrys(t *testing.T) {
	data, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	at := func(value any, keys ...string) any {
		for _, key := range keys {
			object, _ := value.(map[string]any)
			value = object[key]
		}
		return value
	}
	examples, _ := at(raw, "components", "schemas", "ObjectTypesRegistry", "properties", "objectTypes", "examples").([]any)
	if len(examples) == 0 {
		t.Fatal("the spec has no example of the registry's object types")
	}
	leaf, ok := at(examples[0], "leaf").(map[string]any)
	if !ok {
		t.Fatalf("the registry's example has no leaf: %v", examples[0])
	}
	properties, _ := leaf["properties"].(map[string]any)
	var included []string
	for _, name := range leaf["includeProperties"].([]any) {
		included = append(included, name.(string))
	}
	for _, name := range LeafProperties {
		if _, own := properties[name]; !own && !slices.Contains(included, name) {
			t.Errorf("the leaf has no property %s, which the command reads", name)
		}
	}
	if version, _ := leaf["version"].(int); version != LeafVersion {
		t.Errorf("the leaf is of version %v, and the command reads version %d", leaf["version"], LeafVersion)
	}
}

func TestTheBatchesAreTheSpecsOperations(t *testing.T) {
	s := readSpec(t)

	operation(t, s, "post", "/v1/batches", []parameter{{"Idempotency-Key", "header"}}, "201", "Batch")
	if got := s.Paths["/v1/batches"]["post"].RequestBody.Content["application/json"].Schema.Ref; got != "#/components/schemas/CreateBatch" {
		t.Fatalf("POST /v1/batches takes %q", got)
	}
	for schema, value := range map[string]any{"CreateBatch": NewBatch{}, "CreateBatchItem": NewBatchItem{}} {
		found := s.Components.Schemas[schema]
		for _, field := range jsonFields(value) {
			if _, ok := found.Properties[field]; !ok {
				t.Errorf("%s has no field %s, which the client sends", schema, field)
			}
		}
		for _, field := range found.Required {
			if !slices.Contains(jsonFields(value), field) {
				t.Errorf("%s.%s is required, and the client does not send it", schema, field)
			}
		}
	}
	operation(t, s, "get", "/v1/batches", []parameter{{"limit", "query"}}, "200", "BatchList")
	operation(t, s, "get", "/v1/batches/{id}", []parameter{{"id", "path"}}, "200", "Batch")
	fields(t, s, "Batch", Batch{})
	fields(t, s, "BatchCounts", BatchCounts{})
	operation(t, s, "get", "/v1/batches/{id}/uploads", []parameter{{"id", "path"}, {"limit", "query"}, {"startingAfter", "query"}}, "200", "BatchUploadList")
	fields(t, s, "BatchUploadList", batchUploadList{})
	fields(t, s, "BatchUpload", BatchUpload{})
	operation(t, s, "post", "/v1/batches/{id}/start", []parameter{{"id", "path"}, {"Idempotency-Key", "header"}}, "200", "Batch")
	operation(t, s, "post", "/v1/batches/{id}/cancel", []parameter{{"id", "path"}, {"Idempotency-Key", "header"}}, "200", "Batch")
	operation(t, s, "get", "/v1/batches/{id}/items", []parameter{{"id", "path"}, {"limit", "query"}, {"startingAfter", "query"}}, "200", "BatchItemList")
	fields(t, s, "BatchItemList", batchItemList{})
	fields(t, s, "BatchItem", BatchItem{})
	if most := s.Components.Schemas["CreateBatch"].Properties["items"].MaxItems; most != MaxBatchItems {
		t.Fatalf("a batch takes %d photos in the spec, and %d in the client", most, MaxBatchItems)
	}
}

// The codes the client acts on are codes the spec's problem can carry: a
// code renamed by the API fails here, when its spec is pinned, and not in
// a run that no longer knows a quota from a failure.
func TestTheCodesTheClientActsOnAreTheSpecs(t *testing.T) {
	data, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Components struct {
			Schemas struct {
				Problem struct {
					Properties struct {
						Code struct {
							Codes []string `yaml:"x-extensible-enum"`
						} `yaml:"code"`
					} `yaml:"properties"`
				} `yaml:"Problem"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	codes := s.Components.Schemas.Problem.Properties.Code.Codes
	if len(codes) == 0 {
		t.Fatal("the spec's Problem.code lists no codes")
	}
	for _, code := range []string{CodeRateLimited, CodeQuotaExceeded, CodeConcurrencyLimit, CodeBatchExpired, CodeIdempotencyKeyInUse, CodeIdempotencyKeyMismatch, CodeNotFound} {
		if !slices.Contains(codes, code) {
			t.Errorf("%s is not a code of the spec's: %v", code, codes)
		}
	}
}

// known checks that every field value decodes is a field of the spec's
// schema, required or not.
func known(t *testing.T, s spec, schema string, value any) {
	t.Helper()
	found, ok := s.Components.Schemas[schema]
	if !ok {
		t.Fatalf("the spec has no schema %s", schema)
	}
	for _, field := range jsonFields(value) {
		if _, ok := found.Properties[field]; !ok {
			t.Errorf("%s.%s is not a field of the spec's", schema, field)
		}
	}
}

func TestTheRegistryIsTheSpecs(t *testing.T) {
	s := readSpec(t)

	operation(t, s, "get", "/v1/object-types", nil, "200", "ObjectTypesRegistry")
	fields(t, s, "ObjectTypesRegistry", Registry{})
	registry := s.Components.Schemas["ObjectTypesRegistry"]
	for field, schema := range map[string]string{"propertyTemplates": "PropertyDefinition", "objectTypes": "ObjectType"} {
		if got := registry.Properties[field].AdditionalProperties.Ref; got != "#/components/schemas/"+schema {
			t.Errorf("ObjectTypesRegistry.%s holds %s, and the client reads a %s", field, got, schema)
		}
	}
	// An object type's label and words are required; what it holds is
	// not, and the client reads it as none when it is absent.
	known(t, s, "ObjectType", ObjectType{})
	for _, field := range []string{"label", "pluralLabel", "description"} {
		if !slices.Contains(s.Components.Schemas["ObjectType"].Required, field) {
			t.Errorf("ObjectType.%s is not required", field)
		}
	}
	if got := s.Components.Schemas["ObjectType"].Properties["properties"].AdditionalProperties.Ref; got != "#/components/schemas/PropertyDefinition" {
		t.Errorf("ObjectType.properties holds %s", got)
	}
	known(t, s, "PropertyDefinition", PropertyDefinition{})
	for _, field := range []string{"label", "type"} {
		if !slices.Contains(s.Components.Schemas["PropertyDefinition"].Required, field) {
			t.Errorf("PropertyDefinition.%s is not required", field)
		}
	}
	// A value's words: its label required, its hint not.
	if got := s.Components.Schemas["PropertyDefinition"].Properties["valueWords"].AdditionalProperties.Ref; got != "#/components/schemas/ValueWords" {
		t.Errorf("PropertyDefinition.valueWords holds %s", got)
	}
	known(t, s, "ValueWords", ValueWords{})
	if required := s.Components.Schemas["ValueWords"].Required; !slices.Equal(required, []string{"label"}) {
		t.Errorf("ValueWords requires %q", required)
	}
}

// The pads are GET /v1/pads's: the registry, each pad's fields, its
// markers, circles, print and sheets, and the words of its status, its
// dictionary and what it gives a measurement.
func TestThePadsAreTheSpecs(t *testing.T) {
	s := readSpec(t)

	operation(t, s, "get", "/v1/pads", nil, "200", "PadRegistry")
	fields(t, s, "PadRegistry", PadRegistry{})
	known(t, s, "Pad", Pad{})
	for _, field := range jsonFields(Pad{}) {
		if field != "storeUrl" && !slices.Contains(s.Components.Schemas["Pad"].Required, field) {
			t.Errorf("Pad.%s is not required", field)
		}
	}
	for schema, value := range map[string]any{"PadMarker": PadMarker{}, "PadCircle": PadCircle{}, "PadPrint": PadPrint{}, "PadSheet": PadSheet{}} {
		fields(t, s, schema, value)
	}
	pad := s.Components.Schemas["Pad"].Properties
	for field, schema := range map[string]string{"markers": "PadMarker", "circles": "PadCircle"} {
		if got := pad[field].Items.Ref; got != "#/components/schemas/"+schema {
			t.Errorf("Pad.%s holds %s, and the client reads a %s", field, got, schema)
		}
	}
	for field, words := range map[string][]string{"status": {PadCurrent, PadLegacy}, "dictionary": {PadOriginal, Pad4x4}} {
		if got := pad[field].Enum; !slices.Equal(got, words) {
			t.Errorf("Pad.%s takes %q, and the client knows %q", field, got, words)
		}
	}
	if got := pad["provides"].Items.Enum; !slices.Equal(got, []string{PadScale, PadColour}) {
		t.Errorf("Pad.provides takes %q", got)
	}
	if got := s.Components.Schemas["PadCircle"].Properties["role"].Enum; !slices.Equal(got, []string{PadColourRole, PadNeutralRole}) {
		t.Errorf("PadCircle.role takes %q", got)
	}
}

// A workflow's pads are the spec's: inputs.pad, when it says them, with
// the pads' ids and what they must give, in a pad's words.
func TestAWorkflowsPadsAreTheSpecs(t *testing.T) {
	s := readSpec(t)

	known(t, s, "WorkflowInputs", WorkflowInputs{})
	if got := s.Components.Schemas["WorkflowInputs"].Properties["pad"].Ref; got != "#/components/schemas/WorkflowPad" {
		t.Errorf("WorkflowInputs.pad holds %s", got)
	}
	if slices.Contains(s.Components.Schemas["WorkflowInputs"].Required, "pad") {
		t.Error("WorkflowInputs.pad is required, and the client reads it as missing")
	}
	fields(t, s, "WorkflowPad", WorkflowPad{})
	if got := s.Components.Schemas["WorkflowPad"].Properties["needs"].Items.Enum; !slices.Equal(got, []string{PadScale, PadColour}) {
		t.Errorf("WorkflowPad.needs takes %q", got)
	}
}
