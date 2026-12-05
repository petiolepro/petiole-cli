package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// The ticket's "done when", first half: petiole measure --workflow
// leaf-area runs the leaf area and says leaf_area. A workflow's name, with
// hyphens or underscores, and its id call the same one, in measure as in
// status, open and cancel, which find the folder's record by it.
func TestAWorkflowIsCalledByItsName(t *testing.T) {
	ctx := context.Background()
	b := fixtureBench(t)
	b.measureCode = b.measure(ctx, "--workflow", "leaf-area")
	b.expect(ExitOK, "Workflow   leaf_area, which takes JPEG and PNG up to 1 MB\n", "in 1 batch of leaf_area;", "HEIC; leaf_area takes JPEG and PNG",
		"results.csv\n           3 photos measured, 4 leaves\n")
	if strings.Contains(b.stdout.String(), folder.LeafArea) {
		t.Errorf("the lines name the workflow by its id:\n%s", b.stdout.String())
	}
	if record := b.record(); record.Workflow != folder.LeafArea || len(record.Photos) != 5 {
		t.Fatalf("the record is of %q, with %d photos", record.Workflow, len(record.Photos))
	}

	for _, word := range []string{"image-quality", "image_quality", imageQuality} {
		b.measureCode = b.measure(ctx, "--workflow", word, "--dry-run")
		b.expect(ExitOK, "Workflow   image_quality, which takes JPEG and PNG up to 1 MB\n", "a run would send 5 photos in 1 batch of image_quality\n")
	}
	b.measureCode = b.measure(ctx, "--workflow", "image-quality")
	b.expect(ExitOK, "Done       5 sent: 5 measured", "Table      "+filepath.Join("Petiole", imageQuality, "results.csv")+"\n")

	b.measureCode = b.command(ctx, "status", "--workflow", "image-quality")
	b.expect(ExitOK, "           image_quality: 5 photos sent; 5 measured")
	if strings.Contains(b.stdout.String(), "leaf_area:") {
		t.Errorf("status --workflow image-quality said the leaf area's runs:\n%s", b.stdout.String())
	}
	b.measureCode = b.command(ctx, "open", "--workflow", "image-quality")
	if want := filepath.Join(b.dir, "Petiole", imageQuality); b.measureCode != ExitOK || len(b.opened) == 0 || b.opened[len(b.opened)-1] != want {
		t.Errorf("open --workflow image-quality: exit %d, opened %q, not %s", b.measureCode, b.opened, want)
	}
	b.measureCode = b.command(ctx, "cancel", "--workflow", "leaf-area")
	b.expect(ExitOK, "Nothing to cancel")
}

// The ticket's "done when", second half: the API's measurement changes
// version between two runs. The table's algorithm column has both, and
// the last lines say how many photos each measured, that those the older
// did not measure may be measured now, and how to measure the folder
// afresh.
func TestAVersionThatChangedBetweenTwoRunsIsSaid(t *testing.T) {
	ctx := context.Background()
	b := fixtureBench(t)
	b.measureCode = b.measure(ctx)
	b.expect(ExitOK, "results.csv\n           3 photos measured, 4 leaves\n")
	if strings.Contains(b.stdout.String(), "live now") {
		t.Errorf("one version, and versions said:\n%s", b.stdout.String())
	}

	b.api.do(func(f *fakeAPI) { f.version = "1.1.0" })
	b.photo("plot 3/IMG_0007.jpg", "")
	b.measureCode = b.measure(ctx)
	b.expect(ExitOK,
		"1  to send",
		"1  not measured by an earlier version of the measurement, and not sent again: the version live now may measure them",
		"leaf_area measured 3 of these photos with version 1.0.0, and 1 with 1.1.0, the version live now.\n"+
			"leaf_area did not measure 2 of these photos with version 1.0.0; 1.1.0, live now, may measure them.\n"+
			"To measure the folder afresh with 1.1.0, move Petiole/sent.json away and run petiole measure again: every photo is sent again.\n")

	data, err := os.ReadFile(filepath.Join(b.dir, "Petiole", "results.csv"))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if at := slices.Index(rows[0], "algorithm"); at != len(rows[0])-1 {
		t.Fatalf("the table's columns are %q", rows[0])
	}
	algorithm := map[string]string{}
	for _, row := range rows[1:] {
		algorithm[row[0]] = row[len(row)-1]
	}
	for file, want := range map[string]string{
		"plot 1/IMG_0001.jpg": "1.0.0", "plot 2/IMG_0004.jpg": "1.0.0", "plot 2/IMG_0005.jpg": "1.0.0",
		"plot 3/IMG_0007.jpg": "1.1.0", "IMG_0006.heic": "",
	} {
		if algorithm[file] != want {
			t.Errorf("%s has algorithm %q, not %q", file, algorithm[file], want)
		}
	}
	if record := b.record(); record.Photos["plot 3/IMG_0007.jpg"].AlgorithmVersion != "1.1.0" || record.Photos["plot 2/IMG_0004.jpg"].AlgorithmVersion != "1.0.0" {
		t.Errorf("the record keeps %+v and %+v", record.Photos["plot 3/IMG_0007.jpg"], record.Photos["plot 2/IMG_0004.jpg"])
	}
}

// printVersions says nothing of a record of an earlier petiole, whose
// photos say no version, nor of one all on the version live now; it
// orders versions by their numbers.
func TestVersionsAreSaidOnlyWhenTheyDiffer(t *testing.T) {
	leaves := []folder.Leaf{{Leaf: 1}}
	say := func(live string, entries map[string]*folder.Entry) string {
		record, err := folder.LoadRecord(t.TempDir(), folder.LeafArea)
		if err != nil {
			t.Fatal(err)
		}
		record.Photos = entries
		var out bytes.Buffer
		printVersions(Env{Stdout: &out}, record, api.Workflow{ID: folder.LeafArea, AlgorithmVersion: live})
		return out.String()
	}
	measured := func(version string) *folder.Entry {
		return &folder.Entry{Status: folder.StatusSucceeded, Leaves: &leaves, AlgorithmVersion: version}
	}

	if got := say("1.1.0", map[string]*folder.Entry{"a.jpg": measured(""), "b.jpg": {Status: folder.StatusCancelled}}); got != "" {
		t.Errorf("a record without versions:\n%s", got)
	}
	if got := say("1.1.0", map[string]*folder.Entry{"a.jpg": measured("1.1.0")}); got != "" {
		t.Errorf("one version, live:\n%s", got)
	}
	if got := say("", map[string]*folder.Entry{"a.jpg": measured("1.0.0")}); got != "" {
		t.Errorf("an API that says no version:\n%s", got)
	}
	got := say("1.10.0", map[string]*folder.Entry{"a.jpg": measured("1.9.0"), "b.jpg": measured("1.10.0-rc.1"), "c.jpg": measured("1.9.0"), "d.jpg": measured("1.2.0")})
	if want := "leaf_area measured 1 of these photos with version 1.2.0, 2 with 1.9.0, and 1 with 1.10.0-rc.1; the version live now is 1.10.0.\n" +
		"To measure the folder afresh with 1.10.0, move Petiole/sent.json away and run petiole measure again: every photo is sent again.\n"; got != want {
		t.Errorf("got\n%s\nnot\n%s", got, want)
	}
}

// A word that is the name of two workflows the key may use calls
// neither: the API calls the one live, which petiole cannot see. Each is
// called by its id.
func TestANameOfTwoWorkflowsIsRefused(t *testing.T) {
	two := `{"object":"list","data":[` +
		`{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":true},"objectTypes":["leaf"],"algorithmVersion":"1.0.0"},` +
		`{"id":"leaf_area_v2","object":"workflow","name":"Leaf area 2","description":"","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":true},"objectTypes":["leaf"],"algorithmVersion":"2.0.0"}],"hasMore":false}`
	f := workflowsFixture(t, two)
	if code := f.run("workflows", "leaf-area"); code != ExitFailed || f.stderr.String() != "petiole workflows: leaf-area names leaf_area_v1 and leaf_area_v2: give one by its id.\n" {
		t.Errorf("exit %d\n%s", code, f.output())
	}
	if code := f.run("workflows", "leaf_area_v2"); code != ExitOK || !strings.HasPrefix(f.stdout.String(), "leaf_area  Leaf area 2\n") || !strings.Contains(f.stdout.String(), "Measurement  leaf_area_v2, version 2.0.0") {
		t.Errorf("exit %d\n%s", code, f.output())
	}
	if code := f.run("workflows", "photo-check"); code != ExitFailed || f.stderr.String() != "petiole workflows: this key may not use photo-check; it may use leaf_area.\n" {
		t.Errorf("exit %d\n%s", code, f.output())
	}
}
