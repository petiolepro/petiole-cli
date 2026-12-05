package picture

import (
	"fmt"
	"image"
	"math"
)

// The flattened image: PixelsPerMM pixels to the millimetre, HalfMM each
// way from the pad's centre, which holds every pad's markers. A square of
// FlatSize pixels whose middle one is the pad's centre.
const (
	PixelsPerMM = 10
	HalfMM      = 80
	FlatSize    = 2*HalfMM*PixelsPerMM + 1
)

// Plane takes a photo's pixels to the flattened image's and back: from a
// pixel to its fractions of the photo, upright, through the homography to
// millimetres on the pad, then to the flattened image's pixels, x to the
// right and y up on the pad, down the image. A pixel's place is its
// centre's.
type Plane struct {
	toPad, toFlat, fromFlat [9]float64
}

// NewPlane is the plane of a photo of width by height pixels, as it is
// shown, by a calibration_pad's homography: nine numbers, row by row,
// from fractions of the photo to millimetres on the pad.
func NewPlane(width, height int, homography []float64) (*Plane, error) {
	if len(homography) != 9 {
		return nil, fmt.Errorf("the homography has %d numbers, not 9", len(homography))
	}
	fromPixels := [9]float64{1 / float64(width), 0, 0, 0, 1 / float64(height), 0, 0, 0, 1}
	var h [9]float64
	copy(h[:], homography)
	toImage := [9]float64{PixelsPerMM, 0, HalfMM * PixelsPerMM, 0, -PixelsPerMM, HalfMM * PixelsPerMM, 0, 0, 1}
	p := &Plane{toPad: multiply(h, fromPixels)}
	p.toFlat = multiply(toImage, p.toPad)
	var ok bool
	if p.fromFlat, ok = invert(p.toFlat); !ok {
		return nil, fmt.Errorf("the homography cannot be inverted")
	}

	return p, nil
}

// OnPad is where a photo's pixel is on the pad, in millimetres.
func (p *Plane) OnPad(x, y float64) (float64, float64) {
	return through(p.toPad, x, y)
}

// Flat is where a photo's pixel is in the flattened image.
func (p *Plane) Flat(x, y float64) (float64, float64) {
	return through(p.toFlat, x, y)
}

// Flatten draws the photo, upright, as the pad's plane seen from straight
// above: each of the flattened image's pixels from the photo's four
// nearest, weighed by distance; black where the photo does not reach.
func (p *Plane) Flatten(photo *image.RGBA) *image.RGBA {
	flat := image.NewRGBA(image.Rect(0, 0, FlatSize, FlatSize))
	width, height := photo.Bounds().Dx(), photo.Bounds().Dy()
	at := func(x, y int) []uint8 {
		if x < 0 || y < 0 || x >= width || y >= height {
			return black[:]
		}
		return photo.Pix[y*photo.Stride+4*x:][:4]
	}
	for row := range FlatSize {
		for col := range FlatSize {
			sx, sy := through(p.fromFlat, float64(col), float64(row))
			if math.IsNaN(sx) || math.IsNaN(sy) || sx < -1 || sy < -1 || sx > float64(width) || sy > float64(height) {
				continue
			}
			x0, y0 := math.Floor(sx), math.Floor(sy)
			fx, fy := sx-x0, sy-y0
			ix, iy := int(x0), int(y0)
			a, b, c, d := at(ix, iy), at(ix+1, iy), at(ix, iy+1), at(ix+1, iy+1)
			out := flat.Pix[row*flat.Stride+4*col:][:4]
			for i := range 3 {
				v := (1-fy)*((1-fx)*float64(a[i])+fx*float64(b[i])) + fy*((1-fx)*float64(c[i])+fx*float64(d[i]))
				out[i] = uint8(math.Floor(v + 0.5))
			}
			out[3] = 255
		}
	}

	return flat
}

var black = [4]uint8{0, 0, 0, 255}

func through(m [9]float64, x, y float64) (float64, float64) {
	w := m[6]*x + m[7]*y + m[8]
	return (m[0]*x + m[1]*y + m[2]) / w, (m[3]*x + m[4]*y + m[5]) / w
}

func multiply(a, b [9]float64) [9]float64 {
	var m [9]float64
	for r := range 3 {
		for c := range 3 {
			m[3*r+c] = a[3*r]*b[c] + a[3*r+1]*b[3+c] + a[3*r+2]*b[6+c]
		}
	}
	return m
}

func invert(m [9]float64) ([9]float64, bool) {
	det := m[0]*(m[4]*m[8]-m[5]*m[7]) - m[1]*(m[3]*m[8]-m[5]*m[6]) + m[2]*(m[3]*m[7]-m[4]*m[6])
	if det == 0 || math.IsNaN(det) {
		return [9]float64{}, false
	}
	return [9]float64{
		(m[4]*m[8] - m[5]*m[7]) / det, (m[2]*m[7] - m[1]*m[8]) / det, (m[1]*m[5] - m[2]*m[4]) / det,
		(m[5]*m[6] - m[3]*m[8]) / det, (m[0]*m[8] - m[2]*m[6]) / det, (m[2]*m[3] - m[0]*m[5]) / det,
		(m[3]*m[7] - m[4]*m[6]) / det, (m[1]*m[6] - m[0]*m[7]) / det, (m[0]*m[4] - m[1]*m[3]) / det,
	}, true
}
