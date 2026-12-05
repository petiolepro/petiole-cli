package folder

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/petiolepro/petiole-cli/internal/picture"
)

// iccProfile2 is an ICC profile of version 2 whose description is desc.
func iccProfile2(desc string) []byte {
	tag := []byte("desc\x00\x00\x00\x00")
	tag = binary.BigEndian.AppendUint32(tag, uint32(len(desc)+1))
	tag = append(append(tag, desc...), 0)
	profile := make([]byte, 128)
	profile = binary.BigEndian.AppendUint32(profile, 1)
	profile = append(profile, "desc"...)
	profile = binary.BigEndian.AppendUint32(profile, 144)
	profile = binary.BigEndian.AppendUint32(profile, uint32(len(tag)))
	return append(profile, tag...)
}

// iccProfile4 is one of version 4, its description a string of mluc.
func iccProfile4(desc string) []byte {
	var text []byte
	for _, r := range desc {
		text = binary.BigEndian.AppendUint16(text, uint16(r))
	}
	tag := []byte("mluc\x00\x00\x00\x00")
	tag = binary.BigEndian.AppendUint32(tag, 1)
	tag = binary.BigEndian.AppendUint32(tag, 12)
	tag = append(tag, "enUS"...)
	tag = binary.BigEndian.AppendUint32(tag, uint32(len(text)))
	tag = binary.BigEndian.AppendUint32(tag, 28)
	tag = append(tag, text...)
	profile := make([]byte, 128)
	profile = binary.BigEndian.AppendUint32(profile, 1)
	profile = append(profile, "desc"...)
	profile = binary.BigEndian.AppendUint32(profile, 144)
	profile = binary.BigEndian.AppendUint32(profile, uint32(len(tag)))
	return append(profile, tag...)
}

// withSegment is a JPEG with a segment put first, after its start.
func withSegment(data []byte, marker byte, payload []byte) []byte {
	segment := append([]byte{0xff, marker}, binary.BigEndian.AppendUint16(nil, uint16(len(payload)+2))...)
	return append(append(append([]byte{}, data[:2]...), append(segment, payload...)...), data[2:]...)
}

// aJPEG is a photo of width by height, one colour but its top left pixel,
// which is red.
func aJPEG(t *testing.T, width, height int, fill color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, fill)
		}
	}
	for y := range 4 {
		for x := range 4 {
			img.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// A profile's description says the colour space, as the platform tells
// it: sRGB, or IEC 61966, is sRGB; a photo without one is taken as it is.
func TestAPhotosColourSpaceIsItsProfiles(t *testing.T) {
	photo := aJPEG(t, 8, 8, color.RGBA{100, 100, 100, 255})
	icc := func(profile []byte) []byte { return append([]byte("ICC_PROFILE\x00\x01\x01"), profile...) }
	var deflated bytes.Buffer
	z := zlib.NewWriter(&deflated)
	z.Write(iccProfile4("Display P3"))
	z.Close()
	chunk := append([]byte("ICC\x00\x00"), deflated.Bytes()...)
	png := append([]byte("\x89PNG\r\n\x1a\n"), binary.BigEndian.AppendUint32(nil, uint32(len(chunk)))...)
	png = append(append(append(png, "iCCP"...), chunk...), 0, 0, 0, 0)
	png = append(append(png, 0, 0, 0, 0), "IEND\xaeB`\x82"...)

	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"no profile":            {photo, ""},
		"Display P3, version 2": {withSegment(photo, 0xe2, icc(iccProfile2("Display P3"))), "Display P3"},
		"sRGB, version 2":       {withSegment(photo, 0xe2, icc(iccProfile2("sRGB IEC61966-2.1"))), ""},
		"IEC 61966, version 4":  {withSegment(photo, 0xe2, icc(iccProfile4("IEC 61966-2-1 Default RGB"))), ""},
		"Adobe RGB, version 4":  {withSegment(photo, 0xe2, icc(iccProfile4("Adobe RGB (1998)"))), "Adobe RGB (1998)"},
		"a PNG's, Display P3":   {png, "Display P3"},
		"no description":        {withSegment(photo, 0xe2, icc(make([]byte, 132))), "a colour space its profile does not name"},
	} {
		if got := ColourSpace(c.data); got != c.want {
			t.Errorf("%s: %q, not %q", name, got, c.want)
		}
	}
}

func TestAPicturesNameIsItsPhotos(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"plot 1/a.jpg", "jpg"}:  "corrected/plot 1/a.jpg",
		{"plot 1/a.JPEG", "jpg"}: "corrected/plot 1/a.JPEG",
		{"a.png", "jpg"}:         "corrected/a.png.jpg",
		{"a.png", "png"}:         "corrected/a.png",
		{"a.jpg", "png"}:         "corrected/a.jpg.png",
	} {
		if got := PictureName(CorrectedDir, in[0], in[1] == "png"); got != want {
			t.Errorf("%v: %s, not %s", in, got, want)
		}
	}
}

// A photo is written upright, corrected; again only once it has changed;
// and not at all in another colour space.
func TestAPictureIsWrittenUprightCorrectedOnce(t *testing.T) {
	root := t.TempDir()
	photo := aJPEG(t, 40, 20, color.RGBA{128, 128, 128, 255})
	tiff := "MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"
	path := filepath.Join(root, "a.jpg")
	os.WriteFile(path, withSegment(photo, 0xe1, []byte("Exif\x00\x00"+tiff)), 0o644)
	// The grey's linear value is the white: it comes out white.
	grey := 0.2158605001138992
	correction, err := picture.NewCorrection(picture.Reference{Model: picture.ModelWhite, White: []float64{grey, grey, grey}})
	if err != nil {
		t.Fatal(err)
	}
	homography := []float64{160, 0, -80, 0, -160, 80, 0, 0, 1}
	p := Picture{Rel: "a.jpg", Path: path, Correction: correction, Homography: homography, Flatten: true}

	wrote, err := WritePicture(root, p)
	if err != nil || wrote != (Wrote{Corrected: "corrected/a.jpg", Flattened: "flattened/a.jpg"}) {
		t.Fatalf("%+v, %v", wrote, err)
	}
	corrected := decode(t, filepath.Join(root, Out, "corrected", "a.jpg"))
	// Turned a quarter clockwise: 20 wide, 40 high, the red at the top
	// right; the grey, white.
	if b := corrected.Bounds(); b.Dx() != 20 || b.Dy() != 40 {
		t.Fatalf("the picture is %v", b)
	}
	if r, g, _, _ := corrected.At(18, 1).RGBA(); r>>8 < 200 || g>>8 > 60 {
		t.Errorf("the top right is %v, not red", corrected.At(18, 1))
	}
	if r, g, b, _ := corrected.At(10, 20).RGBA(); r>>8 < 250 || g>>8 < 250 || b>>8 < 250 {
		t.Errorf("the grey is %v, not white", corrected.At(10, 20))
	}
	if flat := decode(t, filepath.Join(root, Out, "flattened", "a.jpg")); flat.Bounds().Dx() != picture.FlatSize {
		t.Errorf("the plane is %v", flat.Bounds())
	}

	// Not written again while the photo has not changed.
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(root, Out, "corrected", "a.jpg"), old, old)
	os.Chtimes(path, old.Add(-time.Hour), old.Add(-time.Hour))
	if _, err := WritePicture(root, p); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(root, Out, "corrected", "a.jpg")); !info.ModTime().Equal(old) {
		t.Error("written again, the photo unchanged")
	}
	os.Chtimes(path, time.Now(), time.Now())
	if _, err := WritePicture(root, p); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(root, Out, "corrected", "a.jpg")); info.ModTime().Equal(old) {
		t.Error("not written again, the photo changed")
	}

	icc := append([]byte("ICC_PROFILE\x00\x01\x01"), iccProfile2("Display P3")...)
	os.WriteFile(filepath.Join(root, "p3.jpg"), withSegment(photo, 0xe2, icc), 0o644)
	p.Rel, p.Path = "p3.jpg", filepath.Join(root, "p3.jpg")
	if _, err := WritePicture(root, p); !IsColourSpace(err) {
		t.Errorf("a photo in Display P3: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, Out, "corrected", "p3.jpg")); !os.IsNotExist(err) {
		t.Error("a photo in Display P3 was written")
	}
}

func decode(t *testing.T, name string) image.Image {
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
