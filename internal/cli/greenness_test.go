package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

const greenness = "leaf_greenness_v1"

// The ticket's "done when": over the fixtures, with the fake API's
// greenness results, the lines and the table are as expected, byte for
// byte. A photo's line says its leaves' DGCI under the header that names
// it, and that its colours were not corrected when they say so; the
// colour reference's verdict is left to the table, whose lines count the
// photos not corrected.
func TestGreennessIsInAPhotosLine(t *testing.T) {
	// Read before the bench moves the test to a folder of its own.
	var outcomes map[string]fakeOutcome
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join("testdata", "fixtures-greenness.json"))), &outcomes); err != nil {
		t.Fatal(err)
	}
	registry := readFile(t, filepath.Join("testdata", "object-types-greenness.json"))
	want := readFile(t, filepath.Join("testdata", "fixtures-greenness-expected.csv"))
	b := fixtureBench(t)
	b.api.do(func(f *fakeAPI) {
		f.greenness = true
		f.registry = []byte(registry)
		f.outcomesOf[greenness] = outcomes
	})

	b.measureCode = b.measure(context.Background(), "--plain", "--workflow", "leaf-greenness")
	b.expect(ExitOK,
		"Workflow   leaf_greenness, which takes JPEG and PNG up to 1 MB\n",
		"\n                       leaves  area cm²  DGCI\n",
		"  plot 1/IMG_0001.jpg       2      60.0  0.48 to 0.61\n",
		"  plot 1/IMG_0002.jpg       1      72.0  0.53\n",
		"  plot 2/IMG_0003.png       1      30.0  0.40  colours not corrected\n",
		"  plot 2/IMG_0004.jpg  not measured: The photo does not show the calibration pad (no_markers)\n",
		"Table      "+filepath.Join("Petiole", greenness, "results.csv")+"\n"+
			"           3 photos measured, 4 leaves, 1 with colours not corrected\n"+
			"           3 not measured: 1 image_type_not_allowed, 1 no_detections, 1 no_markers\n",
	)
	if got := b.tableOf(greenness); got != want {
		t.Errorf("the table is\n%s\nnot\n%s", got, want)
	}
}

func TestDGCIIsOneOrARange(t *testing.T) {
	for values, want := range map[[2]float64]string{{0.534, 0.534}: "0.53", {0.481, 0.612}: "0.48 to 0.61", {0.5301, 0.5349}: "0.53"} {
		if got := dgciWords(values[:]); got != want {
			t.Errorf("dgciWords(%v) = %s, not %s", values, got, want)
		}
	}
}
