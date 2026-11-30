package folder

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func exifJPEG(order string, orientation byte) []byte {
	tiff := "MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00" + string(orientation) + "\x00\x00\x00\x00\x00\x00"
	if order == "II" {
		tiff = "II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00" + string(orientation) + "\x00\x00\x00\x00\x00\x00\x00"
	}
	payload := "Exif\x00\x00" + tiff
	// A comment first, as cameras write segments before the EXIF too.
	return []byte("\xff\xd8\xff\xfe\x00\x05abc\xff\xe1" + string([]byte{0, byte(len(payload) + 2)}) + payload + "\xff\xda\x00\x02")
}

func TestOrientationIsReadFromEitherByteOrder(t *testing.T) {
	for _, order := range []string{"II", "MM"} {
		for orientation := byte(1); orientation <= 8; orientation++ {
			if got := Orientation(exifJPEG(order, orientation)); got != int(orientation) {
				t.Errorf("%s orientation %d read as %d", order, orientation, got)
			}
		}
	}
	for name, data := range map[string]string{
		"no EXIF":     "\xff\xd8\xff\xdb\x00\x02\xff\xda",
		"a PNG":       "\x89PNG\r\n\x1a\n",
		"cut short":   "\xff\xd8\xff\xe1\x00\x40Exif",
		"out of band": string(exifJPEG("MM", 9)),
		"nothing":     "",
	} {
		if got := Orientation([]byte(data)); got != 1 {
			t.Errorf("%s: orientation %d", name, got)
		}
	}
}

// An image of two pixels, red then blue, turned as each orientation says.
func TestOrientTurnsThePhotoUpright(t *testing.T) {
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	stored := image.NewRGBA(image.Rect(0, 0, 2, 1))
	stored.SetRGBA(0, 0, red)
	stored.SetRGBA(1, 0, blue)
	for orientation, want := range map[int][]color.RGBA{
		1: {red, blue}, // 2 x 1
		2: {blue, red}, // 2 x 1
		3: {blue, red}, // 2 x 1
		6: {red, blue}, // 1 x 2, top to bottom
		8: {blue, red}, // 1 x 2, top to bottom
	} {
		shown := orient(stored, orientation)
		var got []color.RGBA
		bounds := shown.Bounds()
		for y := range bounds.Dy() {
			for x := range bounds.Dx() {
				got = append(got, shown.RGBAAt(x, y))
			}
		}
		tall := bounds.Dy() == 2
		if tall != (orientation >= 5) || got[0] != want[0] || got[1] != want[1] {
			t.Errorf("orientation %d: %v, %v", orientation, bounds, got)
		}
	}
}

func TestShrinkAveragesWhatEachPixelCovers(t *testing.T) {
	photo := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for x := range 4 {
		for y := range 2 {
			value := uint8(0)
			if x >= 2 {
				value = 200
			}
			photo.SetRGBA(x, y, color.RGBA{value, value, value, 255})
		}
	}

	small := shrink(photo, 2)

	if small.Bounds().Dx() != 2 || small.Bounds().Dy() != 1 || small.RGBAAt(0, 0).R != 0 || small.RGBAAt(1, 0).R != 200 {
		t.Fatalf("shrunk: %v, %v %v", small.Bounds(), small.RGBAAt(0, 0), small.RGBAAt(1, 0))
	}
	if same := shrink(photo, 10); same.Bounds().Dx() != 4 {
		t.Fatal("a photo smaller than the bound was shrunk")
	}
}

func TestMarkedNamesAndAreas(t *testing.T) {
	for rel, want := range map[string]string{"a.jpg": "marked/a.jpg", "plot 1/b.JPEG": "marked/plot 1/b.JPEG", "c.png": "marked/c.png.jpg"} {
		if got := MarkedName(rel); got != want {
			t.Errorf("MarkedName(%q) = %q", rel, got)
		}
	}
	if got := AreaFraction([]Point{{0.1, 0.1}, {0.3, 0.1}, {0.3, 0.3}, {0.1, 0.3}}); got < 0.0399 || got > 0.0401 {
		t.Fatalf("a square of 0.2 is %v of the frame", got)
	}
}

func float(v float64) *float64 { return &v }

// Each photo has its row or rows, and says why it was not measured.
func TestTheTableHasARowForEveryPhotoAndWhy(t *testing.T) {
	root := t.TempDir()
	check := Check{Root: root, Left: []Left{{Rel: "z.heic", Code: CodeTypeNotTaken, Reason: "HEIC"}}}
	for _, rel := range []string{"measured.jpg", "running.jpg", "failed.jpg", "refused.jpg", "unread.jpg", "gone.jpg", "held.jpg", "never.jpg"} {
		check.Photos = append(check.Photos, Photo{Rel: rel})
	}
	record, _ := LoadRecord(root)
	two := []Leaf{{Leaf: 2, AreaCM2: float(5.5)}, {Leaf: 1, AreaCM2: float(10), PerimeterCM: float(12), ScalePxPerCM: float(20.25), Confidence: float(0.9)}}
	record.Photos = map[string]*Entry{
		"measured.jpg": {Analysis: "ana_1", Status: StatusSucceeded, Leaves: &two, Marked: "marked/measured.jpg"},
		"running.jpg":  {Analysis: "ana_2", Status: "queued"},
		"failed.jpg":   {Analysis: "ana_3", Status: StatusFailed, Code: "model_unavailable", Reason: "The model did not answer."},
		"refused.jpg":  {Status: StatusRefused, Code: "image_type_not_allowed", Reason: "The image is of no type the API knows."},
		"unread.jpg":   {Analysis: "ana_4", Status: StatusSucceeded},
		"gone.jpg":     {Analysis: "ana_5", Status: StatusSucceeded, ResultGone: true},
	}

	summary, err := WriteTable(check, record, []Left{{Rel: "held.jpg", Code: "daily_limit", Reason: "waits for the next day"}})
	if err != nil {
		t.Fatal(err)
	}

	data, _ := os.ReadFile(filepath.Join(root, "Petiole", "results.csv"))
	want := `file,leaf,area_cm2,perimeter_cm,scale_px_per_cm,confidence,status,reason,analysis
failed.jpg,,,,,,not_measured,"failed: model_unavailable, The model did not answer.; the next run sends it again",ana_3
gone.jpg,,,,,,not_measured,result_gone: the result is no longer kept: the API keeps one 30 days,ana_5
held.jpg,,,,,,not_measured,daily_limit: waits for the next day,
measured.jpg,1,10,12,20.25,0.9,measured,,ana_1
measured.jpg,2,5.5,,,,measured,,ana_1
never.jpg,,,,,,not_measured,not_sent: not sent yet: run petiole measure again,
refused.jpg,,,,,,not_measured,image_type_not_allowed: The image is of no type the API knows.,
running.jpg,,,,,,not_measured,still_running: still running when the run stopped: run petiole measure again,ana_2
unread.jpg,,,,,,not_measured,"result_not_read: measured, and the result is still to be read: run petiole measure again",ana_4
z.heic,,,,,,not_measured,image_type_not_allowed: HEIC,
`
	if string(data) != want {
		t.Errorf("table:\n%s", data)
	}
	if summary.Measured != 1 || summary.Marked != 1 || summary.Leaves != 2 || summary.NotMeasured != 8 || summary.Why[CodeTypeNotTaken] != 2 {
		t.Fatalf("summary = %+v", summary)
	}
}
