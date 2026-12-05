// Package picture corrects a photo's colours by a colour reference's
// numbers, and draws it again as the calibration pad's plane seen from
// straight above, as the platform publishes both: its test vectors hold
// this package to them.
package picture

import (
	"fmt"
	"image"
	"math"
)

// The models of a correction, as a color_reference names them.
const (
	ModelWhiteBlack = "white_black"
	ModelWhite      = "white"
	ModelMatrix     = "matrix"
	ModelNone       = "none"
)

// Reference is a color_reference's numbers, as far as a correction reads
// them: linear values of the pad's white and black, 0 to 1, and a 3 by 3
// matrix, row by row.
type Reference struct {
	Model  string    `json:"model"`
	White  []float64 `json:"white_rgb"`
	Black  []float64 `json:"black_rgb"`
	Matrix []float64 `json:"matrix"`
}

// Correction corrects 8-bit sRGB pixels by a reference's numbers. Each
// channel is decoded to linear, the black subtracted (white_black, and
// matrix with a black), divided by the white less the black, multiplied by
// the matrix (matrix), clipped to 0 to 1, encoded and rounded half up; with
// none, nothing changes.
type Correction struct {
	model        string
	white, black [3]float64
	matrix       [9]float64
	// table is each channel's 256 values corrected, but with the matrix,
	// which mixes the channels.
	table [3][256]uint8
}

// NewCorrection is the correction of a reference, or what is wrong with
// its numbers.
func NewCorrection(r Reference) (*Correction, error) {
	c := &Correction{model: r.Model}
	switch r.Model {
	case ModelNone:
		return c, nil
	case ModelWhiteBlack, ModelWhite, ModelMatrix:
	default:
		return nil, fmt.Errorf("the correction's model %q is none petiole knows", r.Model)
	}
	if len(r.White) != 3 {
		return nil, fmt.Errorf("the reference's white has %d numbers, not 3", len(r.White))
	}
	copy(c.white[:], r.White)
	if r.Model != ModelWhite && r.Black != nil {
		if len(r.Black) != 3 {
			return nil, fmt.Errorf("the reference's black has %d numbers, not 3", len(r.Black))
		}
		copy(c.black[:], r.Black)
	}
	for i := range 3 {
		if c.white[i]-c.black[i] <= 0 {
			return nil, fmt.Errorf("the reference's white is not above its black")
		}
	}
	if r.Model == ModelMatrix {
		if len(r.Matrix) != 9 {
			return nil, fmt.Errorf("the reference's matrix has %d numbers, not 9", len(r.Matrix))
		}
		copy(c.matrix[:], r.Matrix)
	}
	for i := range 3 {
		for v := range 256 {
			c.table[i][v] = encode(clip((decoded[v] - c.black[i]) / (c.white[i] - c.black[i])))
		}
	}

	return c, nil
}

// Linear is a pixel corrected, clipped, before it is encoded.
func (c *Correction) Linear(r, g, b uint8) [3]float64 {
	in := [3]float64{decoded[r], decoded[g], decoded[b]}
	if c.model == ModelNone {
		return in
	}
	var v [3]float64
	for i := range 3 {
		v[i] = (in[i] - c.black[i]) / (c.white[i] - c.black[i])
	}
	if c.model == ModelMatrix {
		m := c.matrix
		v = [3]float64{
			m[0]*v[0] + m[1]*v[1] + m[2]*v[2],
			m[3]*v[0] + m[4]*v[1] + m[5]*v[2],
			m[6]*v[0] + m[7]*v[1] + m[8]*v[2],
		}
	}

	return [3]float64{clip(v[0]), clip(v[1]), clip(v[2])}
}

// Pixel is a pixel corrected.
func (c *Correction) Pixel(r, g, b uint8) (uint8, uint8, uint8) {
	switch c.model {
	case ModelNone:
		return r, g, b
	case ModelMatrix:
		v := c.Linear(r, g, b)
		return encode(v[0]), encode(v[1]), encode(v[2])
	}

	return c.table[0][r], c.table[1][g], c.table[2][b]
}

// Image corrects every pixel of an image in place; its alpha is left.
func (c *Correction) Image(img *image.RGBA) {
	if c.model == ModelNone {
		return
	}
	for y := range img.Bounds().Dy() {
		row := img.Pix[y*img.Stride:][:4*img.Bounds().Dx()]
		for x := 0; x < len(row); x += 4 {
			row[x], row[x+1], row[x+2] = c.Pixel(row[x], row[x+1], row[x+2])
		}
	}
}

// decoded is each 8-bit sRGB value, linear, by IEC 61966-2-1.
var decoded = func() [256]float64 {
	var table [256]float64
	for v := range 256 {
		c := float64(v) / 255
		if c <= 0.04045 {
			table[v] = c / 12.92
		} else {
			table[v] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	return table
}()

// encode is a linear value, 0 to 1, in 8-bit sRGB, rounded half up.
func encode(v float64) uint8 {
	if v <= 0.0031308 {
		v *= 12.92
	} else {
		v = 1.055*math.Pow(v, 1/2.4) - 0.055
	}

	return uint8(math.Floor(v*255 + 0.5))
}

func clip(v float64) float64 {
	return min(max(v, 0), 1)
}
