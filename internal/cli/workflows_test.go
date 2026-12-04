package cli

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/credentials"
)

// twoWorkflows is the API's list for a key of two workflows: one that
// needs the pad, one that does not.
const twoWorkflows = `{"object":"list","data":[` +
	`{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"The area and perimeter of each leaf in a photo, in cm², measured against the calibration pad beside it.","tags":["Leaf area"],"credits":"0.030","models":["sam2-small-1-0"],"inputs":{"mimeTypes":["image/jpeg","image/png","image/heic"],"maxSizeBytes":20971520,"requiresCalibrationPad":true},"objectTypes":["leaf"],"algorithmVersion":"1.0.0"},` +
	`{"id":"image_quality_v1","object":"workflow","name":"Image quality","description":"Whether a photo is sharp, lit and framed well enough to measure.","tags":[],"credits":"0.000","models":[],"inputs":{"mimeTypes":["image/jpeg","image/png"],"maxSizeBytes":20971520,"requiresCalibrationPad":false},"objectTypes":["photo","calibration_pad"],"algorithmVersion":"1.2.0"}` +
	`],"hasMore":false}`

const leafAreaWords = `leaf_area  Leaf area
  Takes        JPEG, PNG and HEIC up to 20 MB, with the calibration pad in the photo
  Objects      leaf
  Measurement  leaf_area_v1, version 1.0.0

  The area and perimeter of each leaf in a photo, in cm², measured against
  the calibration pad beside it.
`

const imageQualityWords = `image_quality  Image quality
  Takes        JPEG and PNG up to 20 MB, with or without the calibration pad
  Objects      photo, calibration_pad
  Measurement  image_quality_v1, version 1.2.0

  Whether a photo is sharp, lit and framed well enough to measure.
`

func workflowsFixture(t *testing.T, list string) *fixture {
	t.Helper()
	f := newFixture(t)
	f.env[credentials.EnvKey] = testKey
	f.workflows = list

	return f
}

// The ticket's "done when": with a key of two workflows, petiole workflows
// names both with what each takes.
func TestWorkflowsNamesEachWithWhatItTakes(t *testing.T) {
	f := workflowsFixture(t, twoWorkflows)

	if code := f.run("workflows"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, f.output())
	}

	if want := leafAreaWords + "\n" + imageQualityWords; f.stdout.String() != want {
		t.Fatalf("workflows printed:\n%s\nnot:\n%s", f.stdout.String(), want)
	}
	if f.stderr.Len() != 0 || strings.Contains(f.output(), testKey) {
		t.Fatalf("stderr:\n%s", f.stderr.String())
	}
}

// --json says the same, under the API's names.
func TestWorkflowsAsJSONSaysTheSame(t *testing.T) {
	f := workflowsFixture(t, twoWorkflows)

	if code := f.run("workflows", "--json"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, f.output())
	}

	var got workflowsJSON
	if err := json.Unmarshal(f.stdout.Bytes(), &got); err != nil {
		t.Fatalf("%v:\n%s", err, f.stdout.String())
	}
	want := []api.Workflow{
		{
			ID: "leaf_area_v1", Name: "Leaf area",
			Description:      "The area and perimeter of each leaf in a photo, in cm², measured against the calibration pad beside it.",
			Inputs:           api.WorkflowInputs{MimeTypes: []string{"image/jpeg", "image/png", "image/heic"}, MaxSizeBytes: 20971520, RequiresCalibrationPad: true},
			ObjectTypes:      []string{"leaf"},
			AlgorithmVersion: "1.0.0",
		},
		{
			ID: "image_quality_v1", Name: "Image quality",
			Description:      "Whether a photo is sharp, lit and framed well enough to measure.",
			Inputs:           api.WorkflowInputs{MimeTypes: []string{"image/jpeg", "image/png"}, MaxSizeBytes: 20971520},
			ObjectTypes:      []string{"photo", "calibration_pad"},
			AlgorithmVersion: "1.2.0",
		},
	}
	if !reflect.DeepEqual(got.Workflows, want) {
		t.Fatalf("workflows --json:\n%+v\nnot:\n%+v", got.Workflows, want)
	}
	if strings.Contains(f.stdout.String(), "null") {
		t.Fatalf("a list is null:\n%s", f.stdout.String())
	}
}

func TestWorkflowsOfOne(t *testing.T) {
	f := workflowsFixture(t, twoWorkflows)

	if code := f.run("workflows", "image_quality_v1"); code != ExitOK || f.stdout.String() != imageQualityWords {
		t.Fatalf("exit %d:\n%s", code, f.output())
	}

	if code := f.run("workflows", "leaf_area_v1", "--json"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, f.output())
	}
	var one api.Workflow
	if err := json.Unmarshal(f.stdout.Bytes(), &one); err != nil || one.ID != "leaf_area_v1" || !one.Inputs.RequiresCalibrationPad || !slices.Equal(one.ObjectTypes, []string{"leaf"}) {
		t.Fatalf("%v: %+v\n%s", err, one, f.stdout.String())
	}

	for _, asJSON := range []bool{false, true} {
		args := []string{"workflows", "calibration_v1"}
		if asJSON {
			args = append(args, "--json")
		}
		code := f.run(args...)
		if code != ExitFailed || f.stdout.Len() != 0 || f.stderr.String() != "petiole workflows: this key may not use calibration_v1; it may use leaf_area, image_quality.\n" {
			t.Fatalf("%v: exit %d\nstdout:\n%s\nstderr:\n%s", args, code, f.stdout.String(), f.stderr.String())
		}
	}
	if code := f.run("workflows", "leaf_area_v1", "image_quality_v1"); code != ExitUsage {
		t.Fatalf("two workflows given: exit %d", code)
	}
}

// A key with none says so, and where a key is given its workflows.
func TestWorkflowsOfAKeyWithNone(t *testing.T) {
	f := workflowsFixture(t, `{"object":"list","data":[],"hasMore":false}`)

	if code := f.run("workflows"); code != ExitOK || f.stdout.String() != "This key may use no workflow. A key's workflows are chosen when it is made, at "+KeysPage+".\n" {
		t.Fatalf("exit %d:\n%s", code, f.output())
	}

	if code := f.run("workflows", "--json"); code != ExitOK || f.stdout.String() != "{\n  \"workflows\": []\n}\n" {
		t.Fatalf("exit %d:\n%s", code, f.output())
	}

	if code := f.run("workflows", "leaf_area_v1"); code != ExitFailed || !strings.Contains(f.stderr.String(), "this key may not use leaf_area_v1; it may use none.") {
		t.Fatalf("exit %d:\n%s", code, f.output())
	}
}

// What an older API leaves out is said as missing, and never null.
func TestWorkflowsOfAnAPIThatSaysLess(t *testing.T) {
	f := workflowsFixture(t, `{"object":"list","data":[{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":true}}],"hasMore":false}`)

	if code := f.run("workflows"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, f.output())
	}
	want := "leaf_area  Leaf area\n  Takes        JPEG up to 1 MB, with the calibration pad in the photo\n  Objects      none\n  Measurement  leaf_area_v1\n"
	if f.stdout.String() != want {
		t.Fatalf("workflows printed:\n%s\nnot:\n%s", f.stdout.String(), want)
	}

	f.run("workflows", "--json")
	if !strings.Contains(f.stdout.String(), `"objectTypes": []`) || strings.Contains(f.stdout.String(), "null") {
		t.Fatalf("workflows --json:\n%s", f.stdout.String())
	}
}

func TestWorkflowsWithoutAKeySaysHowToSignIn(t *testing.T) {
	f := newFixture(t)

	code := f.run("workflows")

	if code != ExitFailed || f.calls != 0 || f.stdout.Len() != 0 || f.stderr.String() != "petiole workflows: not signed in. Run `petiole login` with a key from "+KeysPage+", or give one in the PETIOLE_API_KEY variable.\n" {
		t.Fatalf("exit %d, %d calls:\n%s", code, f.calls, f.output())
	}
}

func TestWorkflowsWithAKeyThatWasRevokedSaysSo(t *testing.T) {
	f := newFixture(t)
	f.env[credentials.EnvKey] = "ptl_live_revoked0000000000000000000000000000"

	code := f.run("workflows", "--json")

	if code != ExitFailed || f.stdout.Len() != 0 || !strings.Contains(f.stderr.String(), "petiole workflows: The API did not accept the key") {
		t.Fatalf("exit %d:\n%s", code, f.output())
	}
}

func TestWrap(t *testing.T) {
	for _, c := range []struct {
		text  string
		width int
		want  []string
	}{
		{"", 10, []string{""}},
		{"one two three", 7, []string{"one two", "three"}},
		{"one  two\nthree", 20, []string{"one two", "three"}},
		{"a longerthanwidth b", 5, []string{"a", "longerthanwidth", "b"}},
		{"cm² cm² cm²", 7, []string{"cm² cm²", "cm²"}},
	} {
		if got := wrap(c.text, c.width); !slices.Equal(got, c.want) {
			t.Errorf("wrap(%q, %d) = %q, not %q", c.text, c.width, got, c.want)
		}
	}
}
