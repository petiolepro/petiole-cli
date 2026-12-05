package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/credentials"
)

// everyPad is what production's leaf area and calibration take: every
// pad, for its scale.
const everyPad = `"pad":{"designs":["ring-orig","ring-orig-gd","ring-orig-ygdc","small-orig","micro-orig","ring-4x4","ring-4x4-olbm","ring-4x4-kpnw"],"needs":["scale"]}`

// padWorkflows are a key's four workflows, as production's API gives
// them: two that take every pad, one that takes a photo with or without
// one, and the greenness, which takes the four pads with colour.
const padWorkflows = `{"object":"list","data":[` +
	`{"id":"calibration_v1","object":"workflow","name":"Calibration","description":"d","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":true,` + everyPad + `},"objectTypes":["calibration_pad"],"algorithmVersion":"1.1.0"},` +
	`{"id":"image_quality_v1","object":"workflow","name":"Image quality","description":"d","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":false},"objectTypes":["photo"],"algorithmVersion":"1.1.0"},` +
	`{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"d","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":true,` + everyPad + `},"objectTypes":["leaf"],"algorithmVersion":"1.1.0"},` +
	`{"id":"leaf_greenness_v1","object":"workflow","name":"Leaf greenness","description":"d","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":true,` +
	`"pad":{"designs":["ring-orig-gd","ring-orig-ygdc","ring-4x4-olbm","ring-4x4-kpnw"],"needs":["scale","color"]}},"objectTypes":["leaf","color_reference"],"algorithmVersion":"1.0.0"}],"hasMore":false}`

// oldWorkflows are two that need a pad and say no more of it, as before
// the API's 0.12.0.
const oldWorkflows = `{"object":"list","data":[` +
	`{"id":"calibration_v1","object":"workflow","name":"Calibration","description":"d","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":true},"objectTypes":["calibration_pad"],"algorithmVersion":"1.1.0"},` +
	`{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"d","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":true},"objectTypes":["leaf"],"algorithmVersion":"1.1.0"}],"hasMore":false}`

func padsFixture(t *testing.T) *fixture {
	t.Helper()
	f := workflowsFixture(t, padWorkflows)

	return f
}

// The ticket's "done when": petiole pads names the registry's eight pads,
// and beside each the workflows of the key that take it.
func TestPadsNamesEachPadAndTheWorkflowsThatTakeIt(t *testing.T) {
	f := padsFixture(t)
	if code := f.run("pads"); code != ExitOK || f.stderr.Len() > 0 {
		t.Fatalf("exit %d\n%s", code, f.output())
	}
	out := f.stdout.String()
	heads := []string{
		"ring-orig  Leaf pad, no colours\n", "ring-orig-gd  Leaf pad, two greens\n", "ring-orig-ygdc  Leaf pad, four colours (legacy)\n",
		"small-orig  Small pad\n", "micro-orig  Micro pad (legacy)\n", "ring-4x4  Pro pad, no colours (legacy)\n", "ring-4x4-olbm  Pro pad, four dyes (legacy)\n",
		"ring-4x4-kpnw  Pro pad, neutrals\n",
	}
	at := 0
	for _, head := range heads {
		next := strings.Index(out[at:], head)
		if next < 0 {
			t.Fatalf("no %q after the pads before it:\n%s", head, out)
		}
		at += next + len(head)
	}
	// The greenness takes the pads its inputs name, each giving colour.
	if n := strings.Count(out, "  Taken by     calibration, leaf_area\n"); n != 4 {
		t.Errorf("%d pads are taken by calibration and leaf_area alone:\n%s", n, out)
	}
	if n := strings.Count(out, "  Taken by     calibration, leaf_area, leaf_greenness\n"); n != 4 {
		t.Errorf("%d pads are taken by the greenness too:\n%s", n, out)
	}
	if !strings.Contains(out, "ring-orig-gd  Leaf pad, two greens\n  Markers      original ArUco\n  Colours      2: green, dark green\n  Taken by     calibration, leaf_area, leaf_greenness\n") {
		t.Errorf("the two greens' pad is not taken by the greenness:\n%s", out)
	}
	for _, want := range []string{
		"  Markers      original ArUco\n", "  Markers      ArUco 4×4\n", "  Colours      none\n", "  Colours      2: green, dark green\n",
		"\nA legacy pad is no longer handed out, and read in a photo as any other.\n",
		"  Print        A4: https://petiole.pro/assets/pdf/petiole-pro-no-greenness-calibration-pad-for-leaf-area-greenness.pdf\n" +
			"               US Letter: https://petiole.pro/assets/pdf/petiole-pro-calibration-pad-leaf-area-greenness-us-letter.pdf\n",
		"  Buy          https://petiole.pro/store/\n",
		"Print a pad at 100 %, not \"fit to page\": petiole pads <id> says how to check its size.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the pads lack %q", want)
		}
	}
	if strings.Count(out, " (legacy)\n") != 4 || strings.Contains(out, "  Status") || strings.Contains(out, "image_quality") {
		t.Errorf("pads:\n%s", out)
	}

	if code := f.run("pads", "--json"); code != ExitOK {
		t.Fatal(f.output())
	}
	var got padsJSON
	if err := json.Unmarshal(f.stdout.Bytes(), &got); err != nil || got.Version != 1 || len(got.Pads) != 8 {
		t.Fatalf("pads --json: %v\n%s", err, f.stdout.String())
	}
	last := got.Pads[7]
	if last.ID != "ring-4x4-kpnw" || strings.Join(last.Workflows, ",") != "calibration_v1,leaf_area_v1,leaf_greenness_v1" || last.StoreURL != "https://petiole.pro/store/" || last.Print != nil {
		t.Errorf("pads --json's last pad: %+v", last)
	}
	for _, list := range []string{`"circles": null`, `"markers": null`, `"provides": null`, `"workflows": null`} {
		if strings.Contains(f.stdout.String(), list) {
			t.Errorf("pads --json has %s", list)
		}
	}
	if !strings.Contains(f.stdout.String(), `"circles": []`) {
		t.Errorf("no pad says it has no circles:\n%s", f.stdout.String())
	}
}

// One pad is said with its circles, and, printed at home, what to check
// once it is printed: its bar where the sheet has one, else a marker.
func TestOnePadIsSaidWithItsCirclesAndHowToCheckItsPrint(t *testing.T) {
	f := padsFixture(t)
	if code := f.run("pads", "ring-orig-gd"); code != ExitOK {
		t.Fatal(f.output())
	}
	want := `ring-orig-gd  Leaf pad, two greens
  Markers      original ArUco
  Colours      2: green, dark green
               C2  green, DGCI 0.2613
               C3  dark green, DGCI 0.6187
  Taken by     calibration, leaf_area, leaf_greenness
  Print        A4: https://petiole.pro/assets/pdf/petiole-pro-no-greenness-calibration-pad-for-leaf-area-greenness.pdf
               US Letter: https://petiole.pro/assets/pdf/petiole-pro-calibration-pad-leaf-area-greenness-us-letter.pdf

  Print it at 100 %, not "fit to page", then check its size with a ruler: a
  marker's side must be 10 mm.
`
	if f.stdout.String() != want {
		t.Errorf("pads ring-orig-gd:\n%s\nnot\n%s", f.stdout.String(), want)
	}
	f.run("pads", "small-orig")
	if !strings.Contains(f.stdout.String(), "  marker's side must be 15 mm.\n") {
		t.Errorf("the small pad:\n%s", f.stdout.String())
	}
	f.run("pads", "ring-4x4-kpnw")
	if !strings.Contains(f.stdout.String(), "C1  black, a neutral\n") || strings.Contains(f.stdout.String(), "Print it at") {
		t.Errorf("a pad bought, not printed:\n%s", f.stdout.String())
	}

	// A sheet with a bar to check.
	f.pads = strings.Replace(readFile(t, "testdata/pads.json"), `"scaleBarMm": null`, `"scaleBarMm": 100.0`, 1)
	f.run("pads", "ring-orig")
	if !strings.Contains(f.stdout.String(), "a\n  ruler: its bar must be 100 mm long.\n") && !strings.Contains(f.stdout.String(), "its bar must be 100 mm long.") {
		t.Errorf("a sheet with a bar:\n%s", f.stdout.String())
	}
}

func TestAPadOfNoneOfTheRegistrysIsRefused(t *testing.T) {
	f := padsFixture(t)
	if code := f.run("pads", "ring-nope"); code != ExitFailed || f.stdout.Len() > 0 ||
		f.stderr.String() != "petiole pads: no pad ring-nope; the pads are ring-orig, ring-orig-gd, ring-orig-ygdc, small-orig, micro-orig, ring-4x4, ring-4x4-olbm, ring-4x4-kpnw.\n" {
		t.Errorf("exit %d\n%s", code, f.output())
	}
	if code := f.run("pads", "a", "b"); code != ExitUsage {
		t.Errorf("two pads: exit %d", code)
	}
}

// A key whose workflows need no pad has none that takes one; a key not
// signed in is told how to sign in, and nothing is asked of the API.
func TestPadsOfAKeyWithNoWorkflowThatNeedsOne(t *testing.T) {
	f := workflowsFixture(t, `{"object":"list","data":[{"id":"image_quality_v1","object":"workflow","name":"Image quality","description":"d","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1,"requiresCalibrationPad":false}}],"hasMore":false}`)
	f.run("pads")
	if n := strings.Count(f.stdout.String(), "  Taken by     none of this key's workflows\n"); n != 8 {
		t.Errorf("%d pads taken by none:\n%s", n, f.stdout.String())
	}

	g := newFixture(t)
	if code := g.run("pads"); code != ExitFailed || !strings.Contains(g.stderr.String(), "petiole pads: not signed in.") || g.calls != 0 {
		t.Errorf("exit %d, %d calls\n%s", code, g.calls, g.output())
	}
}

// The pads' ids are kept for the shell's completion beside the workflows'
// names, and neither list takes the other's place.
func TestThePadsSeenAreKeptBesideTheWorkflows(t *testing.T) {
	f := padsFixture(t)
	f.cache = t.TempDir()
	f.run("workflows")
	f.run("pads")
	f.env[credentials.EnvKey] = ""
	f.run("completion", "--pads")
	if got := f.stdout.String(); got != "ring-orig\nring-orig-gd\nring-orig-ygdc\nsmall-orig\nmicro-orig\nring-4x4\nring-4x4-olbm\nring-4x4-kpnw\n" {
		t.Errorf("completion --pads:\n%s", got)
	}
	f.run("completion", "--workflows")
	if got := f.stdout.String(); got != "calibration\nimage_quality\nleaf_area\nleaf_greenness\n" {
		t.Errorf("completion --workflows after pads:\n%s", got)
	}
}

// An API that does not say a workflow's pads, as before its 0.12.0: a
// workflow that needs a pad takes every pad that gives a scale.
func TestPadsOfAnAPIThatDoesNotSayAWorkflowsPads(t *testing.T) {
	f := workflowsFixture(t, oldWorkflows)
	f.run("pads")
	if n := strings.Count(f.stdout.String(), "  Taken by     calibration, leaf_area\n"); n != 8 {
		t.Errorf("%d pads taken by both:\n%s", n, f.stdout.String())
	}
}
