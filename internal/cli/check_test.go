package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/folder"
)

const photoCheck = "photo_check_v1"

// checkBench is the fixtures' bench with the platform's check of photos,
// the greenness, and production's registry of object types. The two
// photos given show the pad without colours.
func checkBench(t *testing.T, noColour ...string) *bench {
	t.Helper()
	// Read before the bench moves the test to a folder of its own.
	registry := readFile(t, filepath.Join("testdata", "object-types-check.json"))
	b := fixtureBench(t)
	outcomes := map[string]fakeOutcome{}
	for _, rel := range noColour {
		outcomes[rel] = fakeOutcome{Status: "succeeded", Objects: []json.RawMessage{
			aCheckedPhoto,
			json.RawMessage(`{"objectType":"calibration_pad","objectTypeVersion":2,"objectId":"pad","properties":{"design":"ring-orig","dictionary":"DICT_ARUCO_ORIGINAL","markers_found":20,"scale_px_per_cm":58.1,"tilt_deg":3.0,"verdict":"calibrated","reasons":[]}}`),
			aReadiness(`["calibration","leaf_area"]`, "ready"),
			aReadiness(`["leaf_greenness"]`, "retake", "pad_without_colour"),
		}}
	}
	b.api.do(func(f *fakeAPI) {
		f.greenness, f.photoCheck = true, true
		f.registry = []byte(registry)
		f.outcomesOf[photoCheck] = outcomes
	})

	return b
}

// The ticket's "done when": over the fixtures, with a fake API that gives
// a pad without colour to two photos, petiole check --workflow
// leaf-greenness names the two and why, exits 1, and says all are ready
// for leaf_area; petiole measure --workflow leaf-greenness --checked then
// sends the rest and none of the two.
func TestCheckThenMeasureTheReady(t *testing.T) {
	b := checkBench(t, "plot 1/IMG_0002.jpg", "plot 2/IMG_0004.jpg")

	b.measureCode = b.command(context.Background(), "check", "--plain", "--workflow", "leaf-greenness")
	b.expect(ExitFailed,
		"Check      for leaf_greenness, which takes JPEG and PNG up to 1 MB\n"+
			"Pad        one of 4, each giving a scale and colours: ring-orig-gd, ring-orig-ygdc, ring-4x4-olbm, ring-4x4-kpnw\n",
		"IMG_0006.heic  HEIC; leaf_greenness takes JPEG and PNG\n",
		"  plot 1/IMG_0001.jpg  ready\n",
		"  plot 1/IMG_0002.jpg  retake  This pad has no colour circles\n",
		"  plot 2/IMG_0004.jpg  retake  This pad has no colour circles\n",
		"Done       5 sent: 5 checked\n",
		"Table      "+filepath.Join("Petiole", photoCheck, "results.csv")+"\n"+
			"           5 photos checked\n"+
			"           1 not checked: 1 image_type_not_allowed\n"+
			"Ready      3 of 5 for leaf_greenness\n"+
			"Retake     2  This pad has no colour circles. Use a pad with colour circles: this workflow reads their colours.\n"+
			"Pads       3  ring-orig-ygdc  Leaf pad, four colours\n"+
			"           2  ring-orig       Leaf pad, no colours\n"+
			"Also       5 of 5 ready for calibration\n"+
			"           5 of 5 ready for leaf_area\n",
	)
	if made := b.api.madeOf(photoCheck); len(made) != 5 {
		t.Errorf("the check made analyses of %v", made)
	}

	// The table: a row a photo, whether it is ready for each workflow and
	// why not, then what the check found of the photo and the pad.
	rows := b.rows(photoCheck)
	want := map[string]string{"file": "plot 1/IMG_0002.jpg", "ready_leaf_greenness": "false", "reasons_leaf_greenness": "pad_without_colour",
		"ready_calibration": "true", "ready_leaf_area": "true", "photo_sharpness": "640.5", "calibration_pad_design": "ring-orig",
		"color_reference_model": "", "status": "checked"}
	for column, cell := range want {
		if got := rows[2][column]; got != cell {
			t.Errorf("%s of %s is %q, not %q", column, want["file"], got, cell)
		}
	}
	if got := rows[1]["color_reference_model"] + " " + rows[1]["ready_leaf_greenness"]; got != "white_black true" {
		t.Errorf("IMG_0001.jpg's colour reference and readiness are %s", got)
	}
	if got := rows[0]["file"] + " " + rows[0]["status"] + " " + rows[0]["reason"]; got != "IMG_0006.heic not_checked image_type_not_allowed: HEIC; leaf_greenness takes JPEG and PNG" {
		t.Errorf("the HEIC's row is %s", got)
	}
	if len(rows) != 6 {
		t.Errorf("the table has %d rows", len(rows))
	}

	b.measureCode = b.measure(context.Background(), "--plain", "--workflow", "leaf-greenness", "--checked")
	b.expect(ExitOK,
		"3  to send\n",
		"plot 1/IMG_0002.jpg  its check says to retake it: This pad has no colour circles\n",
		"plot 2/IMG_0004.jpg  its check says to retake it: This pad has no colour circles\n",
		"Done       3 sent: 3 measured\n",
	)
	made := b.api.madeOf(greenness)
	if len(made) != 3 || made["plot 1/IMG_0002.jpg"]+made["plot 2/IMG_0004.jpg"] != 0 {
		t.Errorf("the greenness made analyses of %v", made)
	}
	if got := b.rows(greenness)[2]["reason"]; got != "retake: its check says to retake it: This pad has no colour circles" {
		t.Errorf("IMG_0002.jpg's reason in the greenness's table is %q", got)
	}
}

// madeOf counts the analyses of a workflow made of each file.
func (f *fakeAPI) madeOf(workflow string) map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	made := map[string]int{}
	for _, a := range f.analyses {
		if a.workflow == workflow {
			made[a.file]++
		}
	}

	return made
}

// rows are the folder's table of a workflow, a row each, its cells by
// their column.
func (b *bench) rows(workflow string) []map[string]string {
	b.t.Helper()
	data, err := os.ReadFile(folder.TablePath(b.dir, workflow))
	if err != nil {
		b.t.Fatal(err)
	}
	table, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		b.t.Fatal(err)
	}
	var rows []map[string]string
	for _, row := range table[1:] {
		cells := map[string]string{}
		for i, column := range table[0] {
			cells[column] = row[i]
		}
		rows = append(rows, cells)
	}

	return rows
}

// Every photo ready for the workflow asked: exit 0. A second check sends
// nothing, and says the same of the photos checked before.
func TestCheckEveryPhotoReady(t *testing.T) {
	b := checkBench(t, "plot 1/IMG_0002.jpg", "plot 2/IMG_0004.jpg")
	for range 2 {
		b.measureCode = b.command(context.Background(), "check", "--plain")
		b.expect(ExitOK,
			"Check      for leaf_area, which takes JPEG and PNG up to 1 MB\nPad        a calibration pad, in each photo\n",
			"           5 photos checked\n           1 not checked: 1 image_type_not_allowed\nReady      5 of 5 for leaf_area\n",
			"Also       5 of 5 ready for calibration\n           3 of 5 ready for leaf_greenness\n",
		)
	}
	if b.output() == "" || !contains(b.output(), "5  checked before\n", "Sending    nothing: no photo is new\n") {
		t.Errorf("the second check:\n%s", b.output())
	}
	if made := b.api.madeOf(photoCheck); len(made) != 5 || made["plot 1/IMG_0001.jpg"] != 1 {
		t.Errorf("the check made analyses of %v", made)
	}
}

// --pad asks for one design: a photo of another is to retake, said so.
// A pad that is none of the registry's, or that the workflow does not
// take, is the command line's fault.
func TestCheckForAPad(t *testing.T) {
	b := checkBench(t, "plot 1/IMG_0002.jpg", "plot 2/IMG_0004.jpg")

	b.measureCode = b.command(context.Background(), "check", "--plain", "--pad", "ring-orig-ygdc")
	b.expect(ExitFailed,
		"; --pad asks for ring-orig-ygdc\n",
		"  plot 1/IMG_0002.jpg  retake  the pad is ring-orig, and ring-orig-ygdc was asked for\n",
		"  plot 1/IMG_0001.jpg  ready\n",
		"Ready      3 of 5 for leaf_area\nRetake     2  the pad is not ring-orig-ygdc, which --pad asked for\n",
	)

	for args, want := range map[[2]string]string{
		{"leaf_area", "ring-9"}:         "petiole check: --pad ring-9 is none of the pads; petiole pads lists them.\n",
		{"leaf_greenness", "ring-orig"}: "petiole check: leaf_greenness does not take the pad ring-orig; it takes ring-orig-gd, ring-orig-ygdc, ring-4x4-olbm, ring-4x4-kpnw.\n",
	} {
		if code := b.command(context.Background(), "check", "--workflow", args[0], "--pad", args[1]); code != ExitUsage || b.stderr.String() != want {
			t.Errorf("--workflow %s --pad %s: exit %d\n%s", args[0], args[1], code, b.output())
		}
	}
	if made := b.api.madeOf(photoCheck); len(made) != 5 {
		t.Errorf("the check made analyses of %v", made)
	}
}

// --sample checks photos spread through the folder, and says so.
func TestCheckASample(t *testing.T) {
	b := checkBench(t)

	b.measureCode = b.command(context.Background(), "check", "--plain", "--sample", "2")
	b.expect(ExitOK,
		"2  to send\n",
		"Sample     2 of the folder's 5 photos, spread through it; petiole check without --sample checks them all\n",
		"Ready      2 of 2 for leaf_area\n",
	)
	if made := b.api.madeOf(photoCheck); len(made) != 2 || made["plot 1/IMG_0001.jpg"]+made["plot 2/IMG_0003.png"] != 2 {
		t.Errorf("the check made analyses of %v", made)
	}
	if code := b.command(context.Background(), "check", "--sample", "-1"); code != ExitUsage {
		t.Errorf("--sample -1: exit %d", code)
	}
}

// A key that may not use the check is told why, and what to do.
func TestCheckWithAKeyThatMayNotUseIt(t *testing.T) {
	b := checkBench(t)
	b.api.do(func(f *fakeAPI) { f.photoCheck = false })

	b.measureCode = b.command(context.Background(), "check")
	b.expect(ExitFailed, "petiole check: this key may not use photo_check. A key made before it opened to every organisation does not name it: make one that may at "+KeysPage+".\n")
	b.measureCode = b.measure(context.Background(), "--checked")
	b.expect(ExitFailed, "petiole measure: --checked reads what petiole check found, and this key may not use photo_check.")
	if made := b.api.madeOf(folder.LeafArea); len(made) != 0 {
		t.Errorf("measure --checked made analyses of %v", made)
	}
}

// measure --checked sends no photo that was not checked, nor one changed
// since its check.
func TestMeasureCheckedLeavesWhatWasNotChecked(t *testing.T) {
	b := checkBench(t)
	if code := b.command(context.Background(), "check", "--plain"); code != ExitOK {
		t.Fatal(b.output())
	}
	b.photo("plot 1/IMG_0001.jpg", "another photo")
	b.photo("plot 3/new.jpg", "a new photo")

	b.measureCode = b.measure(context.Background(), "--plain", "--checked")
	b.expect(ExitOK,
		"4  to send\n",
		"plot 1/IMG_0001.jpg  changed since its check: petiole check --workflow leaf_area checks it again\n",
		"plot 3/new.jpg       not checked: petiole check --workflow leaf_area checks it\n",
	)
	if made := b.api.madeOf(folder.LeafArea); len(made) != 4 || made["plot 1/IMG_0001.jpg"]+made["plot 3/new.jpg"] != 0 {
		t.Errorf("measure made analyses of %v", made)
	}
}

// --json: a JSON line an event, a photo's with whether it is ready for
// the workflow checked for, and each readiness with its workflows.
func TestCheckAsJSONLines(t *testing.T) {
	b := checkBench(t, "plot 1/IMG_0002.jpg")

	b.measureCode = b.command(context.Background(), "check", "--json", "--workflow", "leaf_greenness")
	if b.measureCode != ExitFailed {
		t.Errorf("exit %d", b.measureCode)
	}
	ready := map[string]bool{}
	for _, line := range bytes.Split(bytes.TrimSpace(b.stdout.Bytes()), []byte("\n")) {
		var event struct {
			Event    string
			File     string
			Ready    *bool
			Verdicts []struct{ Workflows []string }
		}
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
		if event.Event == lineMeasured {
			named := 0
			for _, verdict := range event.Verdicts {
				named += len(verdict.Workflows)
			}
			if event.Ready == nil || named != 3 {
				t.Errorf("a photo's line: %s", line)
				continue
			}
			ready[event.File] = *event.Ready
		}
	}
	if len(ready) != 5 || ready["plot 1/IMG_0002.jpg"] || !ready["plot 1/IMG_0001.jpg"] {
		t.Errorf("ready: %v", ready)
	}
}

func contains(text string, parts ...string) bool {
	for _, part := range parts {
		if !bytes.Contains([]byte(text), []byte(part)) {
			return false
		}
	}
	return true
}

// In a terminal, the check is the live view: a photo to retake is marked
// as not ready, in the check's own words, f lists it, and the last line
// counts those ready; the plain lines after it are the check's.
func TestCheckLive(t *testing.T) {
	b := checkBench(t, "plot 1/IMG_0002.jpg", "plot 2/IMG_0004.jpg")
	b.screen = newFakeScreen(t, 100, 30)

	b.measureCode = b.command(context.Background(), "check", "--workflow", "leaf_greenness")
	frame := b.screen.last()
	for _, want := range []string{"photo_check for leaf_greenness", "3 ready  2 not ready", "● ready  - not ready",
		"  - plot 1/IMG_0002.jpg  retake  This pad has no colour circles", "  ● plot 1/IMG_0001.jpg  ready",
		"Done. 3 of 5 ready for leaf_greenness: f says why not. Table: " + filepath.Join("Petiole", photoCheck, "results.csv") + ".", "f what is not ready"} {
		if !contains(frame, want) {
			t.Errorf("the last frame lacks %q:\n%s", want, frame)
		}
	}
	b.expect(ExitFailed, "Ready      3 of 5 for leaf_greenness\n", "           5 of 5 ready for leaf_area\n")
}

// commands.json has petiole check, its flags and its exit codes, and
// measure's --checked.
func TestTheReferenceHasCheck(t *testing.T) {
	flags := map[string][]string{}
	exits := map[string]int{}
	for _, command := range reference(t).Commands {
		for _, flag := range command.Flags {
			flags[command.Name] = append(flags[command.Name], flag.Name)
		}
		exits[command.Name] = len(command.ExitCodes)
	}
	if got := flags["check"]; !slices.Equal(got, []string{"json", "pad", "plain", "sample", "workflow"}) || exits["check"] != 3 {
		t.Errorf("check's flags are %v, and %d exit codes", got, exits["check"])
	}
	if !slices.Contains(flags["measure"], "checked") {
		t.Errorf("measure's flags are %v", flags["measure"])
	}
}
