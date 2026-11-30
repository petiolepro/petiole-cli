package run

import (
	"encoding/json"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/api"
)

func TestTheLeavesOfAResultAreNumberedAndScaled(t *testing.T) {
	var manifest api.ResultManifest
	err := json.Unmarshal([]byte(`{"objects":[
		{"objectType":"calibration_pad","objectId":"pad","properties":{}},
		{"objectType":"leaf","objectId":"a","properties":{"area_cm2":12,"perimeter_cm":13.86,"confidence":0.97,
			"polygons":[[{"x":0.1,"y":0.1},{"x":0.3,"y":0.1},{"x":0.3,"y":0.3},{"x":0.1,"y":0.3}]]}},
		{"objectType":"leaf","objectId":"b","properties":{"area_cm2":null,"bbox":{"x":0.5,"y":0.5,"width":0.1,"height":0.1},
			"polygons":[[{"x":0.5,"y":0.5},{"x":0.6,"y":0.5}]]}}
	]}`), &manifest)
	if err != nil {
		t.Fatal(err)
	}

	leaves, outlines := leavesOf(&manifest, 400, 300)

	if len(leaves) != 2 || len(outlines) != 2 {
		t.Fatalf("leaves = %+v", leaves)
	}
	first := leaves[0]
	if first.Leaf != 1 || *first.AreaCM2 != 12 || *first.PerimeterCM != 13.86 || *first.Confidence != 0.97 || *first.ScalePxPerCM != 20 {
		t.Fatalf("the first leaf = %+v", first)
	}
	// No area, and an outline of two points, give no scale; the leaf is
	// still the table's.
	second := leaves[1]
	if second.Leaf != 2 || second.AreaCM2 != nil || second.ScalePxPerCM != nil || outlines[1].Box == nil || outlines[1].Number != 2 {
		t.Fatalf("the second leaf = %+v, %+v", second, outlines[1])
	}

	if leaves, _ := leavesOf(&api.ResultManifest{}, 400, 300); leaves == nil || len(leaves) != 0 {
		t.Fatalf("a result of no leaf is %v, not an empty list", leaves)
	}
	if leaves, _ := leavesOf(&manifest, 0, 0); leaves[0].ScalePxPerCM != nil {
		t.Fatal("a photo of unknown size has a scale")
	}
}
