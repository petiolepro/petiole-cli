package folder

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png" // a photo may be a PNG
	"io"
	"math"
	"os"
	"path"
	"strconv"
	"strings"
)

// Point is a point in fractions of a photo's width and height, as it is
// shown upright.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Box is a box in fractions of a photo's width and height, as it is shown
// upright.
type Box struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Outline is a leaf as it is drawn: its number in the table, and its
// parts, the largest first.
type Outline struct {
	Number   int
	Polygons [][]Point
	Box      *Box
}

const (
	// MarkedDir is the folder of the marked photos, inside Out.
	MarkedDir = "marked"
	// MarkedLongest bounds the longer side of a marked photo, in pixels.
	MarkedLongest = 2000
	markedQuality = 88
)

// markColor is the outlines' and the labels' magenta, which no leaf and
// no pad is.
var markColor = color.RGBA{R: 255, G: 40, B: 160, A: 255}

// MarkedName is where a photo's marked copy goes inside Out: marked/ and
// its path, as a JPEG.
func MarkedName(rel string) string {
	name := path.Join(MarkedDir, rel)
	if ext := strings.ToLower(path.Ext(rel)); ext != ".jpg" && ext != ".jpeg" {
		name += ".jpg"
	}

	return name
}

// ImageSize is a photo's width and height in pixels, as it is stored.
func ImageSize(file string) (int, int, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	config, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, err
	}

	return config.Width, config.Height, nil
}

// AreaFraction is the area of a polygon in fractions of the frame's area.
func AreaFraction(polygon []Point) float64 {
	total := 0.0
	for i := range polygon {
		a, b := polygon[i], polygon[(i+1)%len(polygon)]
		total += a.X*b.Y - b.X*a.Y
	}

	return math.Abs(total) / 2
}

// DrawMarked writes to dst the photo at src as it is shown upright, at
// most MarkedLongest pixels on its longer side, with each outline drawn
// and its number beside it.
func DrawMarked(src, dst string, outlines []Outline) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	photo, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("the photo could not be decoded here: %w", err)
	}
	canvas := orient(shrink(photo, MarkedLongest), Orientation(data))
	width, height := canvas.Bounds().Dx(), canvas.Bounds().Dy()
	longest := max(width, height)
	stroke := max(2, longest/500)
	brush := disc(stroke)

	for _, outline := range outlines {
		for _, polygon := range outline.Polygons {
			for i := range polygon {
				a, b := polygon[i], polygon[(i+1)%len(polygon)]
				line(canvas, a.X*float64(width), a.Y*float64(height), b.X*float64(width), b.Y*float64(height), brush)
			}
		}
	}
	scale := max(2, int(math.Round(float64(longest)/55/7)))
	for _, outline := range outlines {
		x, y, ok := anchor(outline)
		if ok {
			label(canvas, strconv.Itoa(outline.Number), int(x*float64(width)), int(y*float64(height)), scale)
		}
	}

	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, canvas, &jpeg.Options{Quality: markedQuality}); err != nil {
		return err
	}

	return writeWhole(dst, encoded.Bytes())
}

// anchor is where an outline's number goes: the top left of its box, or
// of its first part.
func anchor(outline Outline) (float64, float64, bool) {
	if outline.Box != nil {
		return outline.Box.X, outline.Box.Y, true
	}
	if len(outline.Polygons) == 0 || len(outline.Polygons[0]) == 0 {
		return 0, 0, false
	}
	x, y := 1.0, 1.0
	for _, point := range outline.Polygons[0] {
		x, y = min(x, point.X), min(y, point.Y)
	}

	return x, y, true
}

// shrink is the photo as RGBA, its longer side at most longest pixels,
// each pixel the mean of those it covers.
func shrink(photo image.Image, longest int) *image.RGBA {
	bounds := photo.Bounds()
	full := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(full, full.Bounds(), photo, bounds.Min, draw.Src)
	width, height := bounds.Dx(), bounds.Dy()
	if max(width, height) <= longest {
		return full
	}
	factor := float64(longest) / float64(max(width, height))
	outWidth := max(1, int(math.Round(float64(width)*factor)))
	outHeight := max(1, int(math.Round(float64(height)*factor)))
	out := image.NewRGBA(image.Rect(0, 0, outWidth, outHeight))

	// Each column of the output takes the columns [left[x], left[x+1]).
	left := make([]int, outWidth+1)
	for x := range left {
		left[x] = min(width, int(float64(x)*float64(width)/float64(outWidth)))
	}
	sums := make([]uint32, outWidth*4)
	counts := make([]uint32, outWidth)
	for y := range outHeight {
		top := int(float64(y) * float64(height) / float64(outHeight))
		bottom := max(top+1, min(height, int(float64(y+1)*float64(height)/float64(outHeight))))
		clear(sums)
		clear(counts)
		for row := top; row < bottom; row++ {
			pixels := full.Pix[row*full.Stride:]
			for x := range outWidth {
				for column := left[x]; column < max(left[x]+1, left[x+1]); column++ {
					p := pixels[column*4:]
					sums[x*4] += uint32(p[0])
					sums[x*4+1] += uint32(p[1])
					sums[x*4+2] += uint32(p[2])
					sums[x*4+3] += uint32(p[3])
					counts[x]++
				}
			}
		}
		pixels := out.Pix[y*out.Stride:]
		for x := range outWidth {
			for channel := range 4 {
				pixels[x*4+channel] = uint8((sums[x*4+channel] + counts[x]/2) / counts[x])
			}
		}
	}

	return out
}

// orient turns an image as it is stored into the image as it is shown,
// by its EXIF orientation, 1 to 8.
func orient(stored *image.RGBA, orientation int) *image.RGBA {
	if orientation < 2 || orientation > 8 {
		return stored
	}
	width, height := stored.Bounds().Dx(), stored.Bounds().Dy()
	outWidth, outHeight := width, height
	if orientation >= 5 {
		outWidth, outHeight = height, width
	}
	shown := image.NewRGBA(image.Rect(0, 0, outWidth, outHeight))
	for y := range outHeight {
		for x := range outWidth {
			var sx, sy int
			switch orientation {
			case 2: // mirrored
				sx, sy = width-1-x, y
			case 3: // turned half round
				sx, sy = width-1-x, height-1-y
			case 4: // mirrored upside down
				sx, sy = x, height-1-y
			case 5: // transposed
				sx, sy = y, x
			case 6: // to be turned a quarter clockwise
				sx, sy = y, height-1-x
			case 7: // transversed
				sx, sy = width-1-y, height-1-x
			case 8: // to be turned a quarter anticlockwise
				sx, sy = width-1-y, x
			}
			copy(shown.Pix[y*shown.Stride+x*4:][:4], stored.Pix[sy*stored.Stride+sx*4:][:4])
		}
	}

	return shown
}

// Orientation is a JPEG's EXIF orientation, 1 to 8: how it is to be turned
// to be shown upright. 1 when it says none, or is no JPEG.
func Orientation(data []byte) int {
	orientation := 1
	jpegSegments(data, func(marker byte, segment []byte) bool {
		if marker == 0xe1 && bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
			if found, ok := exifOrientation(segment[6:]); ok {
				orientation = found
				return false
			}
		}
		return true
	})

	return orientation
}

// jpegSegments gives visit each segment of a JPEG before its image's data,
// its marker and its bytes, until visit says to stop. A file that is no
// JPEG has none.
func jpegSegments(data []byte, visit func(marker byte, segment []byte) bool) {
	reader := bufio.NewReader(bytes.NewReader(data))
	var marker [2]byte
	if _, err := io.ReadFull(reader, marker[:]); err != nil || marker != [2]byte{0xff, 0xd8} {
		return
	}
	for {
		if _, err := io.ReadFull(reader, marker[:]); err != nil || marker[0] != 0xff {
			return
		}
		for marker[1] == 0xff {
			b, err := reader.ReadByte()
			if err != nil {
				return
			}
			marker[1] = b
		}
		// The image's data begins, or it ends.
		if marker[1] == 0xda || marker[1] == 0xd9 {
			return
		}
		var size [2]byte
		if _, err := io.ReadFull(reader, size[:]); err != nil {
			return
		}
		length := int(binary.BigEndian.Uint16(size[:])) - 2
		if length < 0 {
			return
		}
		segment := make([]byte, length)
		if _, err := io.ReadFull(reader, segment); err != nil {
			return
		}
		if !visit(marker[1], segment) {
			return
		}
	}
}

// exifOrientation reads tag 0x0112 of IFD0 of an EXIF TIFF header.
func exifOrientation(tiff []byte) (int, bool) {
	if len(tiff) < 8 {
		return 0, false
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0, false
	}
	if order.Uint16(tiff[2:]) != 42 {
		return 0, false
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 0, false
	}
	entries := int(order.Uint16(tiff[ifd:]))
	for i := range entries {
		entry := ifd + 2 + 12*i
		if entry+12 > len(tiff) {
			return 0, false
		}
		if order.Uint16(tiff[entry:]) == 0x0112 && order.Uint16(tiff[entry+2:]) == 3 {
			orientation := int(order.Uint16(tiff[entry+8:]))
			if orientation >= 1 && orientation <= 8 {
				return orientation, true
			}
			return 0, false
		}
	}

	return 0, false
}

// disc is the offsets of a round brush of the given width.
func disc(width int) []image.Point {
	radius := float64(width) / 2
	var points []image.Point
	reach := int(math.Ceil(radius))
	for dy := -reach; dy <= reach; dy++ {
		for dx := -reach; dx <= reach; dx++ {
			if float64(dx*dx+dy*dy) <= radius*radius {
				points = append(points, image.Point{X: dx, Y: dy})
			}
		}
	}

	return points
}

// line draws from (x0, y0) to (x1, y1) with the brush, a pixel's step at
// a time.
func line(canvas *image.RGBA, x0, y0, x1, y1 float64, brush []image.Point) {
	steps := int(math.Ceil(math.Max(math.Abs(x1-x0), math.Abs(y1-y0))))
	for step := 0; step <= steps; step++ {
		t := 0.0
		if steps > 0 {
			t = float64(step) / float64(steps)
		}
		x := int(math.Round(x0 + (x1-x0)*t))
		y := int(math.Round(y0 + (y1-y0)*t))
		for _, offset := range brush {
			point := image.Point{X: x + offset.X, Y: y + offset.Y}
			if point.In(canvas.Rect) {
				canvas.SetRGBA(point.X, point.Y, markColor)
			}
		}
	}
}

// digits are 0 to 9, five pixels wide and seven high.
var digits = [10][7]string{
	{"01110", "10001", "10011", "10101", "11001", "10001", "01110"},
	{"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	{"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	{"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	{"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	{"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	{"00110", "01000", "10000", "11110", "10001", "10001", "01110"},
	{"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	{"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	{"01110", "10001", "10001", "01111", "00001", "00010", "01100"},
}

// label draws a number in white on a magenta box whose top left is near
// (x, y), kept inside the image; each pixel of a digit is scale pixels
// square.
func label(canvas *image.RGBA, number string, x, y, scale int) {
	pad := scale
	width := len(number)*6*scale - scale + 2*pad
	height := 7*scale + 2*pad
	bounds := canvas.Bounds()
	x = max(0, min(x, bounds.Dx()-width))
	y = max(0, min(y, bounds.Dy()-height))
	draw.Draw(canvas, image.Rect(x, y, x+width, y+height), image.NewUniform(markColor), image.Point{}, draw.Src)
	white := image.NewUniform(color.White)
	for i, r := range number {
		glyph := digits[r-'0']
		for row, bits := range glyph {
			for column, bit := range bits {
				if bit != '1' {
					continue
				}
				left := x + pad + i*6*scale + column*scale
				top := y + pad + row*scale
				draw.Draw(canvas, image.Rect(left, top, left+scale, top+scale), white, image.Point{}, draw.Src)
			}
		}
	}
}
