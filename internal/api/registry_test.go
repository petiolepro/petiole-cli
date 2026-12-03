package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// registryJSON is a part of the registry as the API serves it, its
// properties in its own order, which is not the alphabet's.
const registryJSON = `{"version":1,"standardProperties":["mask","cutout"],
"propertyTemplates":{"bbox":{"label":"Box","type":"geometry_bbox"},"polygons":{"label":"Outline","type":"geometry_multipolygon"},"mask":{"label":"Mask","type":"media_mask"}},
"objectTypes":{
 "leaf":{"label":"Leaf","pluralLabel":"Leaves","description":"A leaf.","version":2,"includeProperties":["bbox","polygons"],
  "properties":{"area_cm2":{"label":"Area","type":"number","unit":"cm2"},"perimeter_cm":{"label":"Perimeter","type":"number","unit":"cm"},"confidence":{"label":"Detection confidence","type":"percentage","unit":"ratio"}}},
 "photo":{"label":"Photo","pluralLabel":"Photos","description":"A photo.",
  "properties":{"sharpness":{"label":"Sharpness","type":"number"},"pad":{"label":"Calibration pad","type":"string"},"verdict":{"label":"Verdict","type":"string"},"reasons":{"label":"Reasons to retake","type":"string_list"}}},
 "calibration_pad":{"label":"Calibration pad","pluralLabel":"Calibration pads","description":"The pad.","includeProperties":["bbox"],
  "properties":{"markers_found":{"label":"Markers found","type":"integer"},"marker_ids":{"label":"Marker ids","type":"integer_list"},"verdict":{"label":"Verdict","type":"string"},"reasons":{"label":"Reasons","type":"string_list"}}},
 "leaf_mask":{"label":"Leaf mask","pluralLabel":"Leaf masks","description":"A mask."}
}}`

func TestTheRegistryIsReadWithItsPropertiesInOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/object-types" || r.Header.Get("Authorization") != "Bearer ptl_live_secret" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		w.Write([]byte(registryJSON))
	}))
	defer server.Close()
	client, _ := testClient(server)

	registry, err := client.ObjectTypes(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, property := range registry.ObjectTypes["photo"].Properties {
		names = append(names, property.Name)
	}
	if !slices.Equal(names, []string{"sharpness", "pad", "verdict", "reasons"}) {
		t.Errorf("the photo's properties are %v", names)
	}
	if leaf := registry.ObjectTypes["leaf"]; leaf.Properties[0].Unit != "cm2" || !slices.Equal(leaf.IncludeProperties, []string{"bbox", "polygons"}) {
		t.Errorf("the leaf is %+v", leaf)
	}
	if registry.ObjectTypes["leaf_mask"].Properties != nil {
		t.Errorf("a type without properties has %v", registry.ObjectTypes["leaf_mask"].Properties)
	}
}

func TestATablesColumnsAreTheRegistrysNumbersStringsAndLists(t *testing.T) {
	var registry Registry
	if err := json.Unmarshal([]byte(registryJSON), &registry); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		types []string
		want  []string
	}{
		{[]string{"photo"}, []string{"sharpness", "pad", "verdict", "reasons"}},
		// Geometry is left out; a property two types share is one column.
		{[]string{"leaf"}, []string{"area_cm2", "perimeter_cm", "confidence"}},
		{[]string{"photo", "calibration_pad"}, []string{"sharpness", "pad", "verdict", "reasons", "markers_found", "marker_ids"}},
		{[]string{"leaf_mask", "no_such_type"}, nil},
	} {
		if got := registry.Columns(c.types); !slices.Equal(got, c.want) {
			t.Errorf("Columns(%v) = %v, not %v", c.types, got, c.want)
		}
	}
	for _, c := range []struct {
		objectType string
		n          int
		want       string
	}{{"leaf", 1, "1 leaf"}, {"leaf", 3, "3 leaves"}, {"calibration_pad", 2, "2 calibration pads"}, {"tray", 2, "2 tray"}} {
		if got := registry.Label(c.objectType, c.n); got != c.want {
			t.Errorf("Label(%s, %d) = %q, not %q", c.objectType, c.n, got, c.want)
		}
	}
}
