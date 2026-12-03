package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/folder"
)

const imageQuality = "image_quality_v1"

// fixtureBench is the repository's folder of fixtures, with the outcomes
// of the leaf area and of image_quality_v1.
func fixtureBench(t *testing.T) *bench {
	t.Helper()
	fixtures, err := filepath.Abs(filepath.Join("testdata", "fixtures"))
	if err != nil {
		t.Fatal(err)
	}
	var leafArea, quality map[string]fakeOutcome
	for file, outcomes := range map[string]*map[string]fakeOutcome{"fixtures.json": &leafArea, "fixtures-image-quality.json": &quality} {
		if err := json.Unmarshal([]byte(readFile(t, filepath.Join("testdata", file))), outcomes); err != nil {
			t.Fatal(err)
		}
	}
	b := newBench(t)
	if err := os.CopyFS(b.dir, os.DirFS(fixtures)); err != nil {
		t.Fatal(err)
	}
	b.api.outcomes = leafArea
	b.api.outcomesOf = map[string]map[string]fakeOutcome{imageQuality: quality}

	return b
}

// tableOf is the folder's table of a workflow, each analysis that is the
// record's for its file written ANALYSIS.
func (b *bench) tableOf(workflow string) string {
	b.t.Helper()
	data, err := os.ReadFile(folder.TablePath(b.dir, workflow))
	if err != nil {
		b.t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		b.t.Fatal(err)
	}
	record, err := folder.LoadRecord(b.dir, workflow)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, row := range rows[1:] {
		last := len(row) - 1
		if row[last] == "" {
			continue
		}
		if entry := record.Photos[row[0]]; entry == nil || entry.Analysis != row[last] {
			b.t.Errorf("%s is given analysis %s, and the record of %s has %+v", row[0], row[last], workflow, entry)
		}
		row[last] = "ANALYSIS"
	}
	var out bytes.Buffer
	csv.NewWriter(&out).WriteAll(rows)

	return out.String()
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The ticket's "done when": over the fixtures, image_quality_v1 writes
// its own table, a row a photo with its verdict; the leaf area then sends
// every photo and leaves that table as it was; status names both.
func TestAnotherWorkflowHasItsOwnRecordAndTable(t *testing.T) {
	quality := readFile(t, filepath.Join("testdata", "fixtures-image-quality-expected.csv"))
	leafArea := readFile(t, filepath.Join("testdata", "fixtures-expected.csv"))
	b := fixtureBench(t)

	b.measureCode = b.measure(context.Background(), "--workflow", imageQuality)

	b.expect(ExitOK,
		"for image_quality_v1, which takes JPEG and PNG up to 1 MB.",
		"plot 1/IMG_0001.jpg  checked: measurable",
		"plot 2/IMG_0003.png  checked: retake (blurred)",
		"plot 2/IMG_0005.jpg  checked: retake (too_dark, no_plant)",
		"Done: 5 sent; 5 measured.",
		"What was sent is recorded in "+filepath.Join(b.dir, "Petiole", imageQuality, "sent.json"),
	)
	lines := strings.Split(strings.TrimSpace(b.stdout.String()), "\n")
	if last, want := lines[len(lines)-1], filepath.Join(b.dir, "Petiole", imageQuality, "results.csv")+": 5 photos checked: 3 retake, 2 measurable; 1 not measured: 1 image_type_not_allowed."; last != want {
		t.Errorf("the last line is\n%s\nnot\n%s", last, want)
	}
	if got := b.tableOf(imageQuality); got != quality {
		t.Errorf("the table of image_quality_v1 is\n%s\nnot\n%s", got, quality)
	}
	for _, leafAreas := range []string{"sent.json", "results.csv", "marked"} {
		if _, err := os.Stat(filepath.Join(b.dir, "Petiole", leafAreas)); !os.IsNotExist(err) {
			t.Errorf("image_quality_v1 wrote the leaf area's %s", leafAreas)
		}
	}
	// The record keeps each photo's objects, its verdict among them.
	record, _ := folder.LoadRecord(b.dir, imageQuality)
	if entry := record.Photos["plot 2/IMG_0004.jpg"]; entry == nil || entry.Objects == nil || len(*entry.Objects) != 1 || folder.Text((*entry.Objects)[0].Properties["verdict"]) != "retake" || entry.Leaves != nil {
		t.Fatalf("the record of IMG_0004 is %+v", entry)
	}
	tableOfQuality := readFile(t, folder.TablePath(b.dir, imageQuality))

	// The leaf area sends every photo, as if image_quality_v1 had sent
	// none, and leaves its table as it was.
	b.measureCode = b.measure(context.Background())

	b.expect(ExitOK, "Sending 5 photos in 1 batch of leaf_area_v1", "plot 1/IMG_0001.jpg  measured: 2 leaves, 60.0 cm²", "Done: 5 sent; 4 measured, 1 not measured.")
	if got := b.table(); got != leafArea {
		t.Errorf("the leaf area's table is\n%s\nnot\n%s", got, leafArea)
	}
	if got := readFile(t, folder.TablePath(b.dir, imageQuality)); got != tableOfQuality {
		t.Errorf("the leaf area changed the table of image_quality_v1:\n%s", got)
	}
	for file, made := range b.api.madeFor() {
		if made != 2 {
			t.Errorf("%s has %d analyses, not one of each workflow", file, made)
		}
	}

	// Each run again sends nothing, and keeps its table.
	for _, args := range [][]string{{"--workflow", imageQuality}, nil} {
		b.measureCode = b.measure(context.Background(), args...)
		b.expect(ExitOK, "Nothing new to send.")
	}
	if b.tableOf(imageQuality) != quality || b.table() != leafArea {
		t.Error("a run that sent nothing changed a table")
	}

	// status names both, from a folder inside the measured one.
	t.Chdir(filepath.Join(b.dir, "plot 1"))
	b.measureCode = b.command(context.Background(), "status")
	b.expect(ExitOK, "Folder     "+b.dir+"\n           leaf_area_v1: 5 photos sent; 4 measured, 1 not measured\nBatch      ",
		"\n           image_quality_v1: 5 photos sent; 5 measured\nBatch      ")

	b.measureCode = b.command(context.Background(), "status", "--json")
	var got statusJSON
	if err := json.Unmarshal(b.stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Folder == nil || got.Folder.Workflow != Workflow || len(got.Folders) != 2 || got.Folders[1].Workflow != imageQuality || got.Folders[1].Photos.Measured != 5 {
		t.Fatalf("status --json: %+v", got)
	}

	b.measureCode = b.command(context.Background(), "status", "--workflow", imageQuality)
	b.expect(ExitOK, "           image_quality_v1: 5 photos sent; 5 measured")
	if strings.Contains(b.stdout.String(), "leaf_area_v1:") {
		t.Errorf("status --workflow said another workflow's runs:\n%s", b.stdout.String())
	}

	b.measureCode = b.command(context.Background(), "open", "--workflow", imageQuality)
	b.measureCode = b.command(context.Background(), "open")
	if want := []string{filepath.Join(b.dir, "Petiole", imageQuality), filepath.Join(b.dir, "Petiole")}; len(b.opened) != 2 || b.opened[0] != want[0] || b.opened[1] != want[1] {
		t.Errorf("opened %v, not %v", b.opened, want)
	}
}

// A workflow's id is a folder's name only once the API has it among the
// key's; one that is none is refused before a folder is touched.
func TestAWorkflowTheKeyMayNotUseIsRefused(t *testing.T) {
	b := newBench(t)
	b.photo("IMG_1.jpg", "")

	b.measureCode = b.measure(context.Background(), "--workflow", "../elsewhere")

	b.expect(ExitFailed, "petiole measure: this key may not use ../elsewhere; it may use calibration_v1, image_quality_v1, leaf_area_v1.")
	if _, err := os.Stat(filepath.Join(b.dir, "Petiole")); !os.IsNotExist(err) {
		t.Errorf("a folder of results was made: %v", err)
	}
	for _, command := range []string{"status", "open"} {
		if code := b.command(context.Background(), command, "--workflow", "../elsewhere"); code != ExitUsage || !strings.Contains(b.stderr.String(), `"../elsewhere" names no workflow`) {
			t.Errorf("%s --workflow ../elsewhere: exit %d\n%s", command, code, b.output())
		}
	}
	if code := b.command(context.Background(), "status", "--workflow", imageQuality, b.dir); code != ExitFailed ||
		!strings.Contains(b.stderr.String(), "nothing was measured with image_quality_v1 in "+b.dir+", nor in a folder above it: none has "+filepath.Join("Petiole", imageQuality, "sent.json")) {
		t.Errorf("status of a workflow never run: exit %d\n%s", code, b.output())
	}
}

// petiole alone takes --workflow, as measure does: what it checks for
// and would send is that workflow's.
func TestPetioleAloneTakesAWorkflow(t *testing.T) {
	b := newBench(t)
	b.photo("IMG_1.jpg", "")
	b.screen = newFakeScreen(t, 100, 30)
	exit := make(chan int)

	go func() { exit <- b.command(context.Background(), "--workflow", imageQuality) }()
	b.screen.waitFor("Enter sends 1 photo in 1 batch of image_quality_v1.")
	b.screen.press('q')

	if code := <-exit; code != ExitOK || !strings.Contains(b.stdout.String(), "for image_quality_v1, which takes JPEG and PNG") || b.api.posts != 0 {
		t.Fatalf("exit %d, %d sent:\n%s", code, b.api.posts, b.output())
	}
	b.screen = nil
	if code := b.command(context.Background(), "--no-such-flag"); code != ExitUsage || !strings.Contains(b.stderr.String(), "Usage: petiole [--workflow id]") {
		t.Errorf("petiole --no-such-flag: exit %d\n%s", code, b.output())
	}
	if code := b.command(context.Background(), "--workflow", imageQuality, "-h"); code != ExitOK || !strings.Contains(b.stdout.String(), "petiole measures plants in photos") {
		t.Errorf("petiole --workflow id -h: exit %d\n%s", code, b.output())
	}
}
