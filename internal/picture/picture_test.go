package picture

import (
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// The platform's test pixels of the correction, as it publishes them:
// every pixel out of every case, and its corrected values to 1e-9.
func TestTheCorrectionIsThePlatforms(t *testing.T) {
	var vectors struct {
		Cases []struct {
			Name      string
			Reference Reference
			LeftOut   int `json:"leftOut"`
			Pixels    []struct {
				In        [3]uint8
				Corrected [3]float64
				Out       [3]uint8
			}
		}
	}
	read(t, "color-correction-vectors.json", &vectors)
	models := map[string]bool{}
	for _, c := range vectors.Cases {
		models[c.Reference.Model] = true
		correction, err := NewCorrection(c.Reference)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if len(c.Pixels) < 75 {
			t.Errorf("%s: %d pixels", c.Name, len(c.Pixels))
		}
		for _, pixel := range c.Pixels {
			r, g, b := correction.Pixel(pixel.In[0], pixel.In[1], pixel.In[2])
			if got := [3]uint8{r, g, b}; got != pixel.Out {
				t.Errorf("%s: %v gives %v, not %v", c.Name, pixel.In, got, pixel.Out)
			}
			linear := correction.Linear(pixel.In[0], pixel.In[1], pixel.In[2])
			for i := range 3 {
				if math.Abs(linear[i]-pixel.Corrected[i]) > 1e-9 {
					t.Errorf("%s: %v corrects to %v, not %v", c.Name, pixel.In, linear, pixel.Corrected)
					break
				}
			}
		}
		// The image is corrected as its pixels are.
		img := image.NewRGBA(image.Rect(0, 0, len(c.Pixels), 1))
		for x, pixel := range c.Pixels {
			copy(img.Pix[4*x:], []uint8{pixel.In[0], pixel.In[1], pixel.In[2], 255})
		}
		correction.Image(img)
		for x, pixel := range c.Pixels {
			if got := [3]uint8(img.Pix[4*x : 4*x+3]); got != pixel.Out {
				t.Errorf("%s: the image's %v is %v, not %v", c.Name, pixel.In, got, pixel.Out)
			}
		}
	}
	for _, model := range []string{ModelWhiteBlack, ModelWhite, ModelMatrix, ModelNone} {
		if !models[model] {
			t.Errorf("no case of %s", model)
		}
	}
}

// A reference whose numbers cannot correct anything is refused.
func TestAReferenceThatCannotCorrect(t *testing.T) {
	for name, r := range map[string]Reference{
		"another model":      {Model: "curve", White: []float64{1, 1, 1}},
		"two numbers":        {Model: ModelWhite, White: []float64{1, 1}},
		"white under black":  {Model: ModelWhiteBlack, White: []float64{0.5, 0.5, 0.5}, Black: []float64{0.6, 0.1, 0.1}},
		"a matrix of 4":      {Model: ModelMatrix, White: []float64{1, 1, 1}, Matrix: []float64{1, 0, 0, 1}},
		"a black of 2 items": {Model: ModelWhiteBlack, White: []float64{1, 1, 1}, Black: []float64{0, 0}},
	} {
		if _, err := NewCorrection(r); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// The platform's flattened points: each marker's centre in the photo, on
// the pad and in the flattened image, as the homography puts it.
func TestTheFlatteningIsThePlatforms(t *testing.T) {
	var vectors struct {
		PixelsPerMM float64 `json:"pixelsPerMm"`
		HalfMM      float64 `json:"halfMm"`
		Size        int
		Photos      []struct {
			Photo         string
			Width, Height int
			Homography    []float64
			Points        []struct {
				Marker      int
				PhotoPx     [2]float64 `json:"photoPx"`
				PadMM       [2]float64 `json:"padMm"`
				FlattenedPx [2]float64 `json:"flattenedPx"`
			}
		}
	}
	read(t, "flatten-vectors.json", &vectors)
	if vectors.PixelsPerMM != PixelsPerMM || vectors.HalfMM != HalfMM || vectors.Size != FlatSize {
		t.Fatalf("the vectors flatten at %v px/mm, %v mm each way, %d px", vectors.PixelsPerMM, vectors.HalfMM, vectors.Size)
	}
	for _, photo := range vectors.Photos {
		plane, err := NewPlane(photo.Width, photo.Height, photo.Homography)
		if err != nil {
			t.Fatal(err)
		}
		for _, point := range photo.Points {
			x, y := plane.OnPad(point.PhotoPx[0], point.PhotoPx[1])
			if math.Abs(x-point.PadMM[0]) > 1e-4 || math.Abs(y-point.PadMM[1]) > 1e-4 {
				t.Errorf("%s, marker %d: on the pad at %.5f, %.5f, not %v", photo.Photo, point.Marker, x, y, point.PadMM)
			}
			col, row := plane.Flat(point.PhotoPx[0], point.PhotoPx[1])
			if math.Abs(col-point.FlattenedPx[0]) > 1e-3 || math.Abs(row-point.FlattenedPx[1]) > 1e-3 {
				t.Errorf("%s, marker %d: flattened at %.4f, %.4f, not %v", photo.Photo, point.Marker, col, row, point.FlattenedPx)
			}
		}

		// Drawn again: a dot at each marker's centre in the photo is at
		// its place in the flattened image, and the rest is the photo's.
		img := image.NewRGBA(image.Rect(0, 0, photo.Width, photo.Height))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		for _, point := range photo.Points {
			cx, cy := int(math.Round(point.PhotoPx[0])), int(math.Round(point.PhotoPx[1]))
			for y := cy - 3; y <= cy+3; y++ {
				for x := cx - 3; x <= cx+3; x++ {
					copy(img.Pix[y*img.Stride+4*x:], []uint8{200, 0, 0, 255})
				}
			}
		}
		flat := plane.Flatten(img)
		if flat.Bounds().Dx() != FlatSize || flat.Bounds().Dy() != FlatSize {
			t.Fatalf("the flattened image is %v", flat.Bounds())
		}
		for _, point := range photo.Points {
			col, row := int(math.Round(point.FlattenedPx[0])), int(math.Round(point.FlattenedPx[1]))
			if got := flat.Pix[row*flat.Stride+4*col:][:3]; got[0] < 150 || got[1] > 60 {
				t.Errorf("%s, marker %d: the flattened image at %d, %d is %v, not the dot", photo.Photo, point.Marker, col, row, got)
			}
		}
	}
}

func read(t *testing.T, name string, into any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}
