package folder

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/petiolepro/petiole-cli/internal/picture"
)

// The folders, inside Out, of the pictures petiole correct writes: the
// photos with their colours corrected, and the pad's plane seen from
// straight above. petiole measure sends nothing of Out.
const (
	CorrectedDir = "corrected"
	FlattenedDir = "flattened"
	// JPEGQuality is a picture's, written as a JPEG.
	JPEGQuality = 95
)

// PictureName is where a photo's picture is inside Out, in dir: under the
// photo's own path, with .jpg, or .png, added when its name ends
// otherwise, so no two photos share one.
func PictureName(dir, rel string, asPNG bool) string {
	name := path.Join(dir, rel)
	switch ext := strings.ToLower(path.Ext(rel)); {
	case asPNG && ext != ".png":
		name += ".png"
	case !asPNG && ext != ".jpg" && ext != ".jpeg":
		name += ".jpg"
	}

	return name
}

// A Picture is what petiole correct writes of a photo: the photo, upright,
// its colours corrected; with Flatten and a homography, the pad's plane
// too.
type Picture struct {
	Rel, Path  string
	Correction *picture.Correction
	// Homography is the calibration_pad's; nil when the pad was not fitted.
	Homography []float64
	Flatten    bool
	PNG        bool
}

// Wrote is what WritePicture wrote, or found written since the photo last
// changed: the pictures' paths inside the folder; Flattened is "" when
// none was asked for, or the pad has no plane.
type Wrote struct {
	Corrected, Flattened string
}

// ColourSpaceError is a photo whose ICC profile names a colour space
// other than sRGB. The platform turns such a photo to sRGB by its profile
// before it reads the pad, and the numbers are of that; petiole cannot.
type ColourSpaceError struct {
	Space string
}

func (e ColourSpaceError) Error() string {
	return fmt.Sprintf("its colours are in %s, not sRGB, and petiole cannot turn them to sRGB as the platform did before it read the pad", e.Space)
}

// WritePicture writes a photo's pictures in root's Out, unless they were
// written since the photo last changed.
func WritePicture(root string, p Picture) (Wrote, error) {
	wrote := Wrote{Corrected: PictureName(CorrectedDir, p.Rel, p.PNG)}
	if p.Flatten && p.Homography != nil {
		wrote.Flattened = PictureName(FlattenedDir, p.Rel, p.PNG)
	}
	photo, err := os.Stat(p.Path)
	if err != nil {
		return Wrote{}, err
	}
	fresh := func(rel string) bool {
		out, err := os.Stat(filepath.Join(root, Out, filepath.FromSlash(rel)))
		return err == nil && !out.ModTime().Before(photo.ModTime())
	}
	if fresh(wrote.Corrected) && (wrote.Flattened == "" || fresh(wrote.Flattened)) {
		return wrote, nil
	}

	data, err := os.ReadFile(p.Path)
	if err != nil {
		return Wrote{}, err
	}
	if space := ColourSpace(data); space != "" {
		return Wrote{}, ColourSpaceError{Space: space}
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Wrote{}, fmt.Errorf("it could not be read as an image: %v", err)
	}
	stored := image.NewRGBA(image.Rect(0, 0, decoded.Bounds().Dx(), decoded.Bounds().Dy()))
	draw.Draw(stored, stored.Bounds(), decoded, decoded.Bounds().Min, draw.Src)
	shown := orient(stored, Orientation(data))
	p.Correction.Image(shown)
	if err := writePicture(filepath.Join(root, Out, filepath.FromSlash(wrote.Corrected)), shown, p.PNG); err != nil {
		return Wrote{}, err
	}
	if wrote.Flattened != "" {
		plane, err := picture.NewPlane(shown.Bounds().Dx(), shown.Bounds().Dy(), p.Homography)
		if err != nil {
			return Wrote{Corrected: wrote.Corrected}, fmt.Errorf("the pad's plane could not be drawn: %v", err)
		}
		if err := writePicture(filepath.Join(root, Out, filepath.FromSlash(wrote.Flattened)), plane.Flatten(shown), p.PNG); err != nil {
			return Wrote{Corrected: wrote.Corrected}, err
		}
	}

	return wrote, nil
}

func writePicture(name string, img image.Image, asPNG bool) error {
	var data bytes.Buffer
	var err error
	if asPNG {
		err = png.Encode(&data, img)
	} else {
		err = jpeg.Encode(&data, img, &jpeg.Options{Quality: JPEGQuality})
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}

	return writeWhole(name, data.Bytes())
}

// ColourSpace is the colour space a photo's embedded ICC profile names,
// by its description, when it is not sRGB, as the platform tells it: a
// description that says sRGB or IEC 61966 is sRGB. "" for sRGB, and for a
// photo without a profile, which the platform takes as it is.
func ColourSpace(data []byte) string {
	profile := iccProfile(data)
	if profile == nil {
		return ""
	}
	description := iccDescription(profile)
	words := strings.ToLower(description)
	if strings.Contains(words, "srgb") || strings.Contains(strings.NewReplacer(" ", "", "-", "").Replace(words), "iec61966") {
		return ""
	}
	if description == "" {
		return "a colour space its profile does not name"
	}

	return description
}

// iccProfile is a JPEG's or a PNG's ICC profile; nil when it has none.
func iccProfile(data []byte) []byte {
	if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		for rest := data[8:]; len(rest) >= 12; {
			length := int(binary.BigEndian.Uint32(rest))
			if length < 0 || len(rest) < 12+length {
				return nil
			}
			kind, body := string(rest[4:8]), rest[8:8+length]
			switch kind {
			case "iCCP":
				// Its name, a zero, the method (0, zlib), then the profile.
				at := bytes.IndexByte(body, 0)
				if at < 0 || at+2 > len(body) {
					return nil
				}
				reader, err := zlib.NewReader(bytes.NewReader(body[at+2:]))
				if err != nil {
					return nil
				}
				profile, err := io.ReadAll(io.LimitReader(reader, 16<<20))
				if err != nil {
					return nil
				}
				return profile
			case "IDAT", "IEND":
				return nil
			}
			rest = rest[12+length:]
		}
		return nil
	}

	// A JPEG's profile is in APP2 segments, ICC_PROFILE, each numbered.
	parts := map[byte][]byte{}
	count := byte(0)
	jpegSegments(data, func(marker byte, segment []byte) bool {
		if marker == 0xe2 && bytes.HasPrefix(segment, []byte("ICC_PROFILE\x00")) && len(segment) >= 14 {
			parts[segment[12]], count = segment[14:], segment[13]
		}
		return true
	})
	if len(parts) == 0 {
		return nil
	}
	var profile []byte
	for n := byte(1); n <= count; n++ {
		part, ok := parts[n]
		if !ok {
			return nil
		}
		profile = append(profile, part...)
	}

	return profile
}

// iccDescription is an ICC profile's description, its desc tag: ASCII in
// a profile of version 2, the first of its strings in version 4. "" when
// it has none that can be read.
func iccDescription(profile []byte) string {
	if len(profile) < 132 {
		return ""
	}
	tags := int(binary.BigEndian.Uint32(profile[128:]))
	for i := range min(tags, 1000) {
		entry := 132 + 12*i
		if entry+12 > len(profile) {
			return ""
		}
		if string(profile[entry:entry+4]) != "desc" {
			continue
		}
		offset, size := int(binary.BigEndian.Uint32(profile[entry+4:])), int(binary.BigEndian.Uint32(profile[entry+8:]))
		if offset < 0 || size < 12 || offset+size > len(profile) || offset+size < offset {
			return ""
		}
		tag := profile[offset : offset+size]
		switch string(tag[:4]) {
		case "desc":
			n := int(binary.BigEndian.Uint32(tag[8:]))
			if n <= 0 || 12+n > len(tag) {
				return ""
			}
			return strings.TrimRight(string(tag[12:12+n]), "\x00 ")
		case "mluc":
			if len(tag) < 28 {
				return ""
			}
			length, at := int(binary.BigEndian.Uint32(tag[20:])), int(binary.BigEndian.Uint32(tag[24:]))
			if length < 0 || at < 0 || at+length > len(tag) || length%2 != 0 {
				return ""
			}
			units := make([]uint16, length/2)
			for j := range units {
				units[j] = binary.BigEndian.Uint16(tag[at+2*j:])
			}
			return strings.TrimRight(string(utf16.Decode(units)), "\x00 ")
		}
		return ""
	}

	return ""
}

// IsColourSpace says an error is a photo's colour space.
func IsColourSpace(err error) bool {
	var space ColourSpaceError
	return errors.As(err, &space)
}
