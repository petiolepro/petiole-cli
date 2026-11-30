// Command release makes what a tag's release publishes: petiole built for
// each system, an archive of each with its checksum, the manifests that
// install it, Homebrew's formula, Scoop's manifest and winget's, written
// with those checksums, and commands.json, petiole written out for the
// platform's docs.
//
//	go run ./tools/release -version 0.1.0 -out dist
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/petiolepro/petiole-cli/internal/cli"
)

// Repo is where the releases are.
const Repo = "petiolepro/petiole-cli"

// Target is a system and a processor petiole is built for.
type Target struct {
	OS, Arch string
}

// Targets are the systems of the releases.
var Targets = []Target{
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"linux", "amd64"}, {"linux", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
}

// Archive is a target's archive in a release.
type Archive struct {
	Target
	Name   string
	SHA256 string
}

// URL is where the release serves it.
func (a Archive) URL(version string) string {
	return fmt.Sprintf("https://github.com/%s/releases/download/v%s/%s", Repo, version, a.Name)
}

func archiveName(version string, t Target) string {
	ext := ".tar.gz"
	if t.OS == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("petiole_%s_%s_%s%s", version, t.OS, t.Arch, ext)
}

var semver = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)

func main() {
	version := flag.String("version", "", "the release's version, such as 0.1.0, or v0.1.0")
	out := flag.String("out", "dist", "the folder to write to")
	flag.Parse()
	v := strings.TrimPrefix(*version, "v")
	if !semver.MatchString(v) {
		fmt.Fprintf(os.Stderr, "release: -version is %q, which is no version such as 0.1.0\n", *version)
		os.Exit(2)
	}
	if err := release(v, *out); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func release(version, out string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	// An archive's files are dated as the commit is, so the same commit
	// gives the same archives.
	date := time.Now().UTC()
	if epoch, err := strconv.ParseInt(os.Getenv("SOURCE_DATE_EPOCH"), 10, 64); err == nil {
		date = time.Unix(epoch, 0).UTC()
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		return err
	}
	license, err := os.ReadFile("LICENSE")
	if err != nil {
		return err
	}

	var archives []Archive
	for _, target := range Targets {
		binary, err := build(version, target)
		if err != nil {
			return err
		}
		name := archiveName(version, target)
		files := []file{{name: "petiole", mode: 0o755, data: binary}, {name: "LICENSE", mode: 0o644, data: license}, {name: "README.md", mode: 0o644, data: readme}}
		var data []byte
		if target.OS == "windows" {
			files[0].name = "petiole.exe"
			data, err = zipOf(files, date)
		} else {
			data, err = tarGzOf(files, date)
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, name), data, 0o644); err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		archives = append(archives, Archive{Target: target, Name: name, SHA256: hex.EncodeToString(sum[:])})
		fmt.Printf("%s  %s\n", hex.EncodeToString(sum[:]), name)
	}

	reference, err := Reference(version)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(reference))
	sums := append(append([]Archive(nil), archives...), Archive{Name: ReferenceName, SHA256: hex.EncodeToString(sum[:])})
	fmt.Printf("%s  %s\n", hex.EncodeToString(sum[:]), ReferenceName)

	written := map[string]string{
		"SHA256SUMS":   Checksums(sums),
		"petiole.rb":   Formula(version, archives),
		"petiole.json": Scoop(version, archives),
		"notes.md":     Notes(version, sums),
		ReferenceName:  reference,
	}
	for name, text := range Winget(version, archives, date) {
		written[filepath.Join("winget", name)] = text
	}
	for name, text := range written {
		path := filepath.Join(out, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
	}

	return nil
}

// ReferenceName is the release's file of petiole written out, which the
// platform's docs pin and render.
const ReferenceName = "commands.json"

// Reference is petiole written out for the release version.
func Reference(version string) (string, error) {
	var text bytes.Buffer
	if err := cli.WriteReference(&text, version); err != nil {
		return "", err
	}

	return text.String(), nil
}

// build is petiole for a target: static, without the paths of the machine
// that built it, its version set.
func build(version string, t Target) ([]byte, error) {
	dir, err := os.MkdirTemp("", "petiole-release-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	output := filepath.Join(dir, "petiole")
	command := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w -X main.version="+version, "-o", output, "./cmd/petiole")
	command.Env = append(os.Environ(), "GOOS="+t.OS, "GOARCH="+t.Arch, "CGO_ENABLED=0")
	command.Stdout, command.Stderr = os.Stderr, os.Stderr
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("building for %s/%s: %w", t.OS, t.Arch, err)
	}

	return os.ReadFile(output)
}

type file struct {
	name string
	mode int64
	data []byte
}

func tarGzOf(files []file, date time.Time) ([]byte, error) {
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	gz.ModTime = date
	archive := tar.NewWriter(gz)
	for _, f := range files {
		header := &tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.data)), ModTime: date, Format: tar.FormatPAX, Typeflag: tar.TypeReg}
		if err := archive.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := archive.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}

	return buffer.Bytes(), nil
}

func zipOf(files []file, date time.Time) ([]byte, error) {
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for _, f := range files {
		header := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: date}
		header.SetMode(os.FileMode(f.mode))
		writer, err := archive.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(writer, bytes.NewReader(f.data)); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}

	return buffer.Bytes(), nil
}

// Checksums is the release's SHA256SUMS, as sha256sum writes it, of the
// archives and of commands.json.
func Checksums(archives []Archive) string {
	lines := make([]string, len(archives))
	for i, a := range archives {
		lines[i] = a.SHA256 + "  " + a.Name
	}
	sort.Strings(lines)

	return strings.Join(lines, "\n") + "\n"
}

func find(archives []Archive, os, arch string) Archive {
	for _, a := range archives {
		if a.OS == os && a.Arch == arch {
			return a
		}
	}
	panic("no archive for " + os + "/" + arch)
}
