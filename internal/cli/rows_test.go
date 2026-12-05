package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// A path inside the folder the command runs in is said from it; one
// anywhere else, whole.
func TestAPathIsSaidAsItIsReached(t *testing.T) {
	here := t.TempDir()
	t.Chdir(here)
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(here, "Petiole", "results.csv")
	if got, want := near(inside), filepath.Join("Petiole", "results.csv"); got != want {
		t.Errorf("near(%s) = %s, not %s", inside, got, want)
	}
	elsewhere := filepath.Join(filepath.Dir(here), "elsewhere", "Petiole", "results.csv")
	if got := near(elsewhere); got != elsewhere {
		t.Errorf("near(%s) = %s", elsewhere, got)
	}
}

// The photos' lines keep their columns: the figures under the header,
// words where a photo has none, and a name longer than the column pushes
// out its own line alone.
func TestThePhotosLinesKeepTheirColumns(t *testing.T) {
	var out bytes.Buffer
	rows := &photoRows{w: &out, width: 9, figures: true, dgci: true}
	area := 1234.56
	rows.write("a/1.jpg", "", figuresOf([]*float64{&area, nil}, []float64{0.481, 0.612}))
	one := figuresOf([]*float64{nil}, nil)
	one.uncorrected, one.note = true, "its leaves could not be drawn"
	rows.write("a/2.jpg", "", one)
	rows.write("a/3.jpg", "not measured: no_markers", nil)
	rows.write("a/a-long-name.jpg", "", figuresOf([]*float64{&area}, []float64{0.5}))
	want := "\n" +
		"             leaves  area cm²  DGCI\n" +
		"  a/1.jpg         2    1234.6  0.48 to 0.61\n" +
		"  a/2.jpg         1                  colours not corrected; its leaves could not be drawn\n" +
		"  a/3.jpg    not measured: no_markers\n" +
		"  a/a-long-name.jpg       1    1234.6  0.50\n"
	if out.String() != want {
		t.Errorf("the lines are\n%s\nnot\n%s", out.String(), want)
	}

	// Without the header, a photo's leaves are said in words.
	out.Reset()
	rows = &photoRows{w: &out, width: 7}
	rows.write("a/1.jpg", "1 leaf, 1234.6 cm²", figuresOf([]*float64{&area}, nil))
	if want := "\n  a/1.jpg  1 leaf, 1234.6 cm²\n"; out.String() != want {
		t.Errorf("the line is %q, not %q", out.String(), want)
	}
}

// Counts are aligned to the right under their label, and a count of none
// has no line.
func TestCountsAreAlignedUnderTheirLabel(t *testing.T) {
	var out bytes.Buffer
	indent := countRows(&out, "Photos", []counted{{1200, "to send"}, {0, "measured before"}, {3, "not sent"}})
	listRows(&out, indent+2, [][2]string{{"a.heic", "HEIC"}, {"notes.jpg", "no image"}})
	want := "Photos     1,200  to send\n" +
		"               3  not sent\n" +
		"                    a.heic     HEIC\n" +
		"                    notes.jpg  no image\n"
	if out.String() != want {
		t.Errorf("the lines are\n%s\nnot\n%s", out.String(), want)
	}
}
