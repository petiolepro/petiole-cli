// Package folder is a folder of photos as the command line measures it:
// the check of its files against what the workflow takes, the record of
// what was sent beside them, and the plan of what to send now.
package folder

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Out is the folder beside the photos that the command line writes to.
// Every folder of that name is left out of a check, so neither what was
// written nor a folder inside that was measured on its own is sent.
const Out = "Petiole"

// headBytes is enough of a file to tell its type, as the API reads it.
const headBytes = 16

// Takes is what a workflow takes, as its inputs say.
type Takes struct {
	Workflow string
	// Types are media types such as image/jpeg.
	Types    []string
	MaxBytes int64
}

// Photo is a file of the folder that the workflow takes.
type Photo struct {
	// Rel is its path inside the folder, with forward slashes.
	Rel  string
	Path string
	// Type is its media type, told by its first bytes.
	Type    string
	Size    int64
	ModTime time.Time
}

// Left is a file that is not sent, and why.
type Left struct {
	Rel string
	// Code names why, as the table's reason begins: the API's own code
	// where the API would refuse the file the same way.
	Code   string
	Reason string
}

// The codes of a file that is not sent.
const (
	CodeTypeNotTaken = "image_type_not_allowed"
	CodeTooLarge     = "image_too_large"
	CodeEmpty        = "empty"
	CodeUnreadable   = "unreadable"
)

// Check is a folder's files, as the workflow takes them.
type Check struct {
	// Root is the folder.
	Root string
	// Photos are the files to measure, in the order of their paths.
	Photos []Photo
	// Left are the images, or files named as images, that are not sent.
	Left []Left
	// Others counts the files that are no image and not named as one,
	// which are left alone without a word each.
	Others int
}

// Scan checks the files of the folder at path, and of the folders inside
// it, against what the workflow takes. path may also be one file, which
// is then checked alone in its folder. Hidden files and folders, and the
// folders named Out, are left out.
func Scan(path string, takes Takes) (Check, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return Check{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return Check{}, err
	}
	if !info.IsDir() {
		check := Check{Root: filepath.Dir(path)}
		check.take(filepath.Base(path), path, info, takes)
		return check, nil
	}

	check := Check{Root: path}
	err = filepath.WalkDir(path, func(file string, entry fs.DirEntry, err error) error {
		if file == path {
			return err
		}
		rel, _ := filepath.Rel(path, file)
		rel = filepath.ToSlash(rel)
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if err != nil {
			check.Left = append(check.Left, Left{Rel: rel, Code: CodeUnreadable, Reason: "could not be read: " + reasonOf(err)})
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if strings.EqualFold(name, Out) {
				return filepath.SkipDir
			}
			return nil
		}
		// A link is followed to a file, never to a folder, which could
		// lead back into this one.
		info, err := os.Stat(file)
		if err != nil {
			check.Left = append(check.Left, Left{Rel: rel, Code: CodeUnreadable, Reason: "could not be read: " + reasonOf(err)})
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		check.take(rel, file, info, takes)
		return nil
	})

	return check, err
}

// take checks one file and files it as a photo, a file left out, or one
// of the others.
func (c *Check) take(rel, path string, info fs.FileInfo, takes Takes) {
	kind, err := sniffFile(path)
	if err != nil {
		c.Left = append(c.Left, Left{Rel: rel, Code: CodeUnreadable, Reason: "could not be read: " + reasonOf(err)})
		return
	}
	named := imageExtensions[strings.ToLower(filepath.Ext(rel))]
	switch {
	case kind == "" && !named:
		c.Others++
	case kind == "" && info.Size() == 0:
		c.Left = append(c.Left, Left{Rel: rel, Code: CodeEmpty, Reason: "empty"})
	case kind == "" || !contains(takes.Types, kind):
		what := "its content is no image the API knows, whatever its name"
		if kind != "" {
			what = typeName(kind)
			if named && sniffName(rel) != kind && sniffName(rel) != "" {
				what += ", whatever its name"
			}
		}
		c.Left = append(c.Left, Left{Rel: rel, Code: CodeTypeNotTaken, Reason: fmt.Sprintf("%s; %s takes %s", what, takes.Workflow, typeNames(takes.Types))})
	case takes.MaxBytes > 0 && info.Size() > takes.MaxBytes:
		c.Left = append(c.Left, Left{Rel: rel, Code: CodeTooLarge, Reason: fmt.Sprintf("%s; %s takes up to %s", Size(info.Size()), takes.Workflow, Size(takes.MaxBytes))})
	default:
		c.Photos = append(c.Photos, Photo{Rel: rel, Path: path, Type: kind, Size: info.Size(), ModTime: info.ModTime()})
	}
}

// sniffFile is the media type of the file at path, by its first bytes.
func sniffFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	head := make([]byte, headBytes)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}

	return Sniff(head[:n]), nil
}

// heicBrands are the brands of an HEIC's ftyp box, at bytes 8 to 12, as
// the API reads them.
var heicBrands = map[string]bool{"heic": true, "heix": true, "heim": true, "heis": true, "hevc": true, "hevx": true, "mif1": true, "msf1": true}

// Sniff is the media type of an image that starts with head: JPEG, PNG
// and HEIC as the API tells them, and the other common images by name
// only, since the API takes none of them. "" when it is no image.
func Sniff(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(head) >= 12 && string(head[4:8]) == "ftyp" && heicBrands[string(head[8:12])]:
		return "image/heic"
	case len(head) >= 12 && string(head[4:8]) == "ftyp" && (string(head[8:12]) == "avif" || string(head[8:12]) == "avis"):
		return "image/avif"
	case bytes.HasPrefix(head, []byte("II*\x00")), bytes.HasPrefix(head, []byte("MM\x00*")):
		return "image/tiff"
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "image/webp"
	case bytes.HasPrefix(head, []byte("GIF87a")), bytes.HasPrefix(head, []byte("GIF89a")):
		return "image/gif"
	case bytes.HasPrefix(head, []byte("BM")) && len(head) >= 14:
		return "image/bmp"
	}

	return ""
}

// imageExtensions are the names of files that are taken for images,
// whatever is in them.
var imageExtensions = map[string]bool{
	".jpg": true, ".jpeg": true, ".jpe": true, ".png": true, ".heic": true, ".heif": true, ".avif": true,
	".tif": true, ".tiff": true, ".webp": true, ".gif": true, ".bmp": true,
	".dng": true, ".raw": true, ".cr2": true, ".cr3": true, ".nef": true, ".arw": true, ".orf": true, ".rw2": true,
}

// sniffName is the media type a file's name says, or "".
func sniffName(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".jpe":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".heic", ".heif":
		return "image/heic"
	}

	return ""
}

var names = map[string]string{
	"image/jpeg": "JPEG", "image/png": "PNG", "image/heic": "HEIC", "image/avif": "AVIF",
	"image/tiff": "TIFF", "image/webp": "WebP", "image/gif": "GIF", "image/bmp": "BMP",
}

func typeName(kind string) string {
	if name, ok := names[kind]; ok {
		return name
	}

	return kind
}

// typeNames lists media types by name: "JPEG and PNG".
func typeNames(kinds []string) string {
	named := make([]string, len(kinds))
	for i, kind := range kinds {
		named[i] = typeName(kind)
	}
	switch len(named) {
	case 0:
		return "no image"
	case 1:
		return named[0]
	}

	return strings.Join(named[:len(named)-1], ", ") + " and " + named[len(named)-1]
}

// Size says a number of bytes for a person: 24.3 MB, as 2^20 bytes to the
// MB, which is how the API's limits are round.
func Size(n int64) string {
	switch {
	case n >= 1<<20:
		text := fmt.Sprintf("%.1f", float64(n)/(1<<20))
		return strings.TrimSuffix(text, ".0") + " MB"
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}

	return fmt.Sprintf("%d bytes", n)
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}

	return false
}

// reasonOf is an error of the file system without the path it names,
// which its line already shows.
func reasonOf(err error) string {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err.Error()
	}

	return err.Error()
}
