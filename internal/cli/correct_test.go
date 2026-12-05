package cli

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const colourCalibration = "color_calibration_v1"

// discColour is the pad's white disc as the photo shows it: warm, its
// three channels apart.
var discColour = color.RGBA{230, 214, 190, 255}

// correctBench is a bench with the platform's colour calibration and
// production's registry of object types; outcomes end the photos they
// name.
func correctBench(t *testing.T, outcomes map[string]fakeOutcome) *bench {
	t.Helper()
	registry := readFile(t, filepath.Join("testdata", "object-types-check.json"))
	b := newBench(t)
	b.api.do(func(f *fakeAPI) {
		f.colourCalibration = true
		f.registry = []byte(registry)
		f.outcomesOf = map[string]map[string]fakeOutcome{colourCalibration: outcomes}
	})

	return b
}

// discPhoto is a photo of 160 by 160 pixels, green, with the white disc
// in its middle; with icc, that ICC profile's description.
func discPhoto(t *testing.T, icc string) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	for y := range 160 {
		for x := range 160 {
			c := color.RGBA{70, 120, 50, 255}
			if (x-80)*(x-80)+(y-80)*(y-80) <= 30*30 {
				c = discColour
			}
			img.Set(x, y, c)
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	data := out.Bytes()
	if icc != "" {
		tag := binary.BigEndian.AppendUint32([]byte("desc\x00\x00\x00\x00"), uint32(len(icc)+1))
		tag = append(append(tag, icc...), 0)
		profile := binary.BigEndian.AppendUint32(make([]byte, 128), 1)
		profile = binary.BigEndian.AppendUint32(append(profile, "desc"...), 144)
		profile = append(binary.BigEndian.AppendUint32(profile, uint32(len(tag))), tag...)
		payload := append([]byte("ICC_PROFILE\x00\x01\x01"), profile...)
		segment := append([]byte{0xff, 0xe2}, binary.BigEndian.AppendUint16(nil, uint16(len(payload)+2))...)
		data = append(append(append([]byte{0xff, 0xd8}, segment...), payload...), data[2:]...)
	}

	return string(data)
}

// tinted is a reference whose white is the disc's colour over 0.85: the
// disc comes out a grey of 0.85, linear.
func tinted() json.RawMessage {
	var white [3]float64
	for i, c := range []uint8{discColour.R, discColour.G, discColour.B} {
		white[i] = math.Pow((float64(c)/255+0.055)/1.055, 2.4) / 0.85
	}
	return json.RawMessage(fmt.Sprintf(`{"objectType":"color_reference","objectTypeVersion":1,"objectId":"color_reference","properties":{"design":"ring-orig-ygdc","model":"white",`+
		`"white_rgb":[%v,%v,%v],"verdict":"usable","reasons":[]}}`, white[0], white[1], white[2]))
}

// The ticket's "done when": over a photo of the pad, the corrected
// photo's white disc reads the same in its three channels, within 2
// levels; a photo with a clipped white, and one in Display P3, are listed
// and not written. The pad's plane is the photo seen from above. petiole
// measure sends nothing of what correct wrote, and a second run writes
// nothing again.
func TestCorrectAFolder(t *testing.T) {
	b := correctBench(t, map[string]fakeOutcome{
		"disc.jpg": {Status: "succeeded", Objects: []json.RawMessage{tinted(), aPadFillingThePhoto}},
		"clipped.jpg": {Status: "succeeded", Objects: []json.RawMessage{json.RawMessage(`{"objectType":"color_reference","objectTypeVersion":1,"objectId":"color_reference",` +
			`"properties":{"design":"ring-orig-ygdc","model":"none","verdict":"retake","reasons":["white_clipped"]}}`)}},
	})
	b.file("disc.jpg", discPhoto(t, ""))
	b.file("clipped.jpg", discPhoto(t, ""))
	b.file("p3.jpg", discPhoto(t, "Display P3"))

	b.measureCode = b.command(context.Background(), "correct", "--plain", "--flatten")
	b.expect(ExitFailed,
		"Correct    with color_calibration, which takes JPEG and PNG up to 20 MB\n"+
			"Writes     "+filepath.Join("Petiole", "corrected")+", for looking at and for other tools: petiole measures the photos as they were sent, and sends nothing of Petiole\n",
		"  disc.jpg     Corrected by the pad's white alone\n",
		"  clipped.jpg  retake: The pad's white is washed out\n",
		"           3 photos checked\n           calibration pad: 2 calibrated\n           colour reference: 2 usable, 1 retake\n",
		"Corrected  1 photo in "+filepath.Join("Petiole", "corrected")+": upright, as JPEG at quality 95\n",
		"Flattened  1 photo in "+filepath.Join("Petiole", "flattened")+": the pad's plane from straight above, 10 pixels to the millimetre, 80 mm each way from its centre\n",
		"Left out   2  not corrected\n"+
			"                clipped.jpg  retake: The pad's white is washed out\n"+
			"                p3.jpg       its colours are in Display P3, not sRGB, and petiole cannot turn them to sRGB as the platform did before it read the pad\n",
	)
	for _, rel := range []string{"clipped.jpg", "p3.jpg"} {
		if _, err := os.Stat(filepath.Join(b.dir, "Petiole", "corrected", rel)); !os.IsNotExist(err) {
			t.Errorf("%s was written", rel)
		}
	}

	// The disc, white: its three channels the same, within 2 levels; a
	// grey of 0.85 is 237.
	corrected := readImage(t, filepath.Join(b.dir, "Petiole", "corrected", "disc.jpg"))
	sameGrey(t, "the corrected disc", corrected.At(80, 80))
	// The pad's plane: the photo's middle is the pad's centre, its middle
	// pixel, and the photo 160 mm across.
	flat := readImage(t, filepath.Join(b.dir, "Petiole", "flattened", "disc.jpg"))
	if flat.Bounds().Dx() != 1601 || flat.Bounds().Dy() != 1601 {
		t.Fatalf("the plane is %v", flat.Bounds())
	}
	sameGrey(t, "the plane's centre", flat.At(800, 800))
	if r, g, _, _ := flat.At(800, 100).RGBA(); g>>8 < r>>8+20 {
		t.Errorf("the plane at 800, 100 is %v, not the green around the disc", flat.At(800, 100))
	}

	// measure sends the three photos, and nothing of Petiole.
	b.measureCode = b.measure(context.Background(), "--plain", "--dry-run")
	b.expect(ExitOK, "3  to send\n")

	// Again: nothing sent, nothing written again, the same said.
	info, err := os.Stat(filepath.Join(b.dir, "Petiole", "corrected", "disc.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	b.measureCode = b.command(context.Background(), "correct", "--plain", "--flatten")
	b.expect(ExitFailed, "Sending    nothing: no photo is new\n", ": upright, as JPEG at quality 95\n", "Left out   2  not corrected\n")
	if again, _ := os.Stat(filepath.Join(b.dir, "Petiole", "corrected", "disc.jpg")); !again.ModTime().Equal(info.ModTime()) {
		t.Error("the corrected photo was written again")
	}
	if made := b.api.madeOf(colourCalibration); len(made) != 3 || made["disc.jpg"] != 1 {
		t.Errorf("the calibration made analyses of %v", made)
	}
}

// Every photo corrected: exit 0; --png writes PNG, beside the photo's own
// name.
func TestCorrectAsPNG(t *testing.T) {
	b := correctBench(t, map[string]fakeOutcome{"disc.jpg": {Status: "succeeded", Objects: []json.RawMessage{tinted(), aPadFillingThePhoto}}})
	b.file("disc.jpg", discPhoto(t, ""))

	b.measureCode = b.command(context.Background(), "correct", "--plain", "--png")
	b.expect(ExitOK, ": upright, as PNG\n")
	file, err := os.Open(filepath.Join(b.dir, "Petiole", "corrected", "disc.jpg.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	img, err := png.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	sameGrey(t, "the PNG's disc", img.At(80, 80))
	if _, err := os.Stat(filepath.Join(b.dir, "Petiole", "flattened")); !os.IsNotExist(err) {
		t.Error("a plane was written, unasked")
	}
}

// A key that may not use the calibration is told why, and what to do.
func TestCorrectWithAKeyThatMayNotUseIt(t *testing.T) {
	b := correctBench(t, nil)
	b.api.do(func(f *fakeAPI) { f.colourCalibration = false })
	b.file("disc.jpg", discPhoto(t, ""))

	b.measureCode = b.command(context.Background(), "correct")
	b.expect(ExitFailed, "petiole correct: this key may not use color_calibration. A key made before it opened to every organisation does not name it: make one that may at "+KeysPage+".\n")
}

// The reference has correct, its flags and its exit codes.
func TestTheReferenceHasCorrect(t *testing.T) {
	for _, command := range reference(t).Commands {
		if command.Name != "correct" {
			continue
		}
		var flags []string
		for _, flag := range command.Flags {
			flags = append(flags, flag.Name)
		}
		if fmt.Sprint(flags) != "[flatten plain png]" || len(command.ExitCodes) != 3 || command.Usage != "petiole correct [--flatten] [--plain] [--png] [folder or photo]" {
			t.Errorf("correct: %v, %d exit codes, %s", flags, len(command.ExitCodes), command.Usage)
		}
		return
	}
	t.Error("the reference has no correct")
}

func readImage(t *testing.T, name string) image.Image {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// sameGrey says a pixel is the grey of 0.85, 237, its three channels
// within 2 levels of each other and of it.
func sameGrey(t *testing.T, what string, c color.Color) {
	t.Helper()
	r, g, b, _ := c.RGBA()
	levels := []int{int(r >> 8), int(g >> 8), int(b >> 8)}
	least, most := min(levels[0], levels[1], levels[2]), max(levels[0], levels[1], levels[2])
	if most-least > 2 || least < 235 || most > 239 {
		t.Errorf("%s is %v, not a grey of 237 within 2 levels", what, levels)
	}
}
