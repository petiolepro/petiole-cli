package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/picture"
)

// correctWorkflow is the platform's colour calibration, by its name:
// petiole correct sends the photos to it.
const correctWorkflow = "color_calibration"

// The colour reference, as the registry names it, and the codes of a photo
// whose colours are not corrected.
const (
	referenceObject = "color_reference"
	codeNoReference = "no_color_reference"
	codeNotUsable   = "not_corrected"
	codeColourSpace = "color_space"
	codeNotWritten  = "not_written"
)

// correctOptions are petiole correct's flags.
type correctOptions struct {
	flatten, png, plain bool
}

// correcting is what makes a session petiole correct's: what it writes,
// and, once it has, what it wrote and what not.
type correcting struct {
	flatten, png bool
	registry     api.Registry
	written      int
	flattened    int
	// noPlane are the photos written without their pad's plane, which
	// --flatten asked for: the pad was not fitted.
	noPlane    []string
	notWritten []folder.Left
}

// runCorrect sends a folder's photos to the platform's colour calibration,
// and writes each, upright, its colours corrected by the numbers it read
// of the pad, to Petiole/corrected; with --flatten, the pad's plane seen
// from straight above too, to Petiole/flattened.
func runCorrect(ctx context.Context, env Env, o correctOptions, paths []string) int {
	path := "."
	if len(paths) == 1 {
		path = paths[0]
	}
	c := &correcting{flatten: o.flatten, png: o.png}
	s, code := prepare(ctx, env, prepareOptions{name: "petiole correct", path: path, workflow: correctWorkflow, mode: c})
	if s == nil {
		return code
	}
	c.registry = s.registry
	if env.Screen != nil && !o.plain && s.hasFiles() {
		return live(ctx, env, s, false)
	}
	s.printCheck()
	if !s.hasFiles() {
		fmt.Fprintln(env.Stdout, "No photo here to correct.")
		return ExitFailed
	}

	return s.plainRun(ctx)
}

// firstLine says what the run is, and what the pictures it writes are for.
func (c *correcting) firstLine(s *session, where string) string {
	return fmt.Sprintf("Correcting the colours of the photos in %s with %s, which takes %s up to %s. "+
		"The pictures it writes, in %s, are for looking at and for other tools: petiole measures the photos as they were sent, and sends nothing of %s.",
		where, folder.Name(s.workflow.ID), folder.TypeNames(s.takes.Types), folder.Size(s.takes.MaxBytes), filepath.Join(folder.Out, folder.CorrectedDir), folder.Out)
}

// line says what the calibration read of the pad: the correction it makes,
// or why the photo is not corrected, in the registry's words.
func (c *correcting) line(objects []folder.Object) (string, bool) {
	reference, found := objectOf(objects, referenceObject)
	if !found {
		return "measured; the pad's colours were not read", false
	}
	if left, ok := c.usable(reference); !ok {
		return left.Reason, false
	}

	return c.registry.Words(referenceObject, "model", folder.Text(reference.Properties["model"])).Label, true
}

// usable says whether a colour reference can correct its photo, and if
// not, why, in the registry's words.
func (c *correcting) usable(reference folder.Object) (folder.Left, bool) {
	if folder.Text(reference.Properties["verdict"]) == codeRetake {
		var labels []string
		for _, reason := range folder.Texts(reference.Properties["reasons"]) {
			labels = append(labels, c.registry.Words(referenceObject, "reasons", reason).Label)
		}
		return folder.Left{Code: codeRetake, Reason: "retake: " + strings.Join(labels, "; ")}, false
	}
	if model := folder.Text(reference.Properties["model"]); model == picture.ModelNone {
		words := c.registry.Words(referenceObject, "model", model)
		reason := words.Label
		if words.Hint != "" {
			reason += ": " + strings.TrimSuffix(words.Hint, ".")
		}
		return folder.Left{Code: codeNotUsable, Reason: reason}, false
	}

	return folder.Left{}, true
}

// finish writes the table, then each photo measured, its colours
// corrected, and with --flatten its pad's plane; a few at a time.
func (c *correcting) finish(s *session, why []folder.Left) (folder.Summary, error) {
	summary, err := folder.WriteTable(s.check, s.record, why, s.columns)
	c.written, c.flattened, c.noPlane, c.notWritten = 0, 0, nil, nil

	type job struct {
		at  int
		pic folder.Picture
	}
	type done struct {
		wrote folder.Wrote
		left  *folder.Left
	}
	results := make([]done, len(s.check.Photos))
	var jobs []job
	for at, photo := range s.check.Photos {
		entry := s.record.Photos[photo.Rel]
		if entry == nil || entry.Status != folder.StatusSucceeded || !entry.HasResult() || entry.Objects == nil {
			continue
		}
		objects := *entry.Objects
		reference, found := objectOf(objects, referenceObject)
		if !found {
			results[at].left = &folder.Left{Rel: photo.Rel, Code: codeNoReference, Reason: "the pad's colours were not read"}
			continue
		}
		if left, ok := c.usable(reference); !ok {
			left.Rel = photo.Rel
			results[at].left = &left
			continue
		}
		var numbers picture.Reference
		raw, _ := json.Marshal(reference.Properties)
		json.Unmarshal(raw, &numbers)
		correction, err := picture.NewCorrection(numbers)
		if err != nil {
			results[at].left = &folder.Left{Rel: photo.Rel, Code: codeNotUsable, Reason: err.Error()}
			continue
		}
		pic := folder.Picture{Rel: photo.Rel, Path: photo.Path, Correction: correction, Flatten: c.flatten, PNG: c.png}
		if pad, found := objectOf(objects, padObject); found {
			json.Unmarshal(pad.Properties["homography"], &pic.Homography)
		}
		jobs = append(jobs, job{at, pic})
	}

	queue := make(chan job)
	var wait sync.WaitGroup
	for range min(runtime.NumCPU(), 4) {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for j := range queue {
				wrote, err := folder.WritePicture(s.check.Root, j.pic)
				results[j.at].wrote = wrote
				switch {
				case folder.IsColourSpace(err):
					results[j.at].left = &folder.Left{Rel: j.pic.Rel, Code: codeColourSpace, Reason: err.Error()}
				case err != nil:
					results[j.at].left = &folder.Left{Rel: j.pic.Rel, Code: codeNotWritten, Reason: "not written: " + folder.ReasonOf(err)}
				}
			}
		}()
	}
	for _, j := range jobs {
		queue <- j
	}
	close(queue)
	wait.Wait()

	for at, result := range results {
		if result.wrote.Corrected != "" && result.left == nil {
			c.written++
		}
		if result.wrote.Flattened != "" && result.left == nil {
			c.flattened++
		} else if c.flatten && result.wrote.Corrected != "" && result.left == nil {
			c.noPlane = append(c.noPlane, s.check.Photos[at].Rel)
		}
		if result.left != nil {
			c.notWritten = append(c.notWritten, *result.left)
		}
	}

	return summary, err
}

// printEnd says the table, then where the corrected photos are, and the
// pads' planes, and each photo not corrected, with why. It returns 1 when
// a photo measured was not corrected, or none was.
func (c *correcting) printEnd(s *session, summary folder.Summary) int {
	w := s.env.Stdout
	printTable(s.env, summary, s.registry)
	format := fmt.Sprintf("JPEG at quality %d", folder.JPEGQuality)
	if c.png {
		format = "PNG"
	}
	if c.written > 0 {
		fmt.Fprintf(w, "The photos, upright, their colours corrected, are in %s: %d %s, as %s.\n",
			filepath.Join(s.check.Root, folder.Out, folder.CorrectedDir), c.written, plural(c.written, "photo", "photos"), format)
	}
	if c.flattened > 0 {
		fmt.Fprintf(w, "The pad's plane, seen from straight above at %d pixels to the millimetre, %d mm each way from its centre, is in %s: %d %s.\n",
			picture.PixelsPerMM, picture.HalfMM, filepath.Join(s.check.Root, folder.Out, folder.FlattenedDir), c.flattened, plural(c.flattened, "photo", "photos"))
	}
	if n := len(c.noPlane); n > 0 {
		fmt.Fprintf(w, "%d %s no plane of the pad, whose markers were not fitted: %s.\n", n, plural(n, "photo has", "photos have"), strings.Join(c.noPlane, ", "))
	}
	if n := len(c.notWritten); n > 0 {
		fmt.Fprintf(w, "%d %s not corrected:\n", n, plural(n, "photo was", "photos were"))
		rows := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		for _, left := range c.notWritten {
			fmt.Fprintf(rows, "  %s\t%s\n", left.Rel, left.Reason)
		}
		rows.Flush()
		return ExitFailed
	}
	if c.written == 0 {
		fmt.Fprintln(w, "No photo was corrected.")
		return ExitFailed
	}

	return ExitOK
}

func (c *correcting) doneWords(s *session, summary folder.Summary) string {
	words := fmt.Sprintf("%d corrected, in %s", c.written, filepath.Join(folder.Out, folder.CorrectedDir))
	if n := len(c.notWritten); n > 0 {
		words += fmt.Sprintf("; %d not: f says why, as the lines after do", n)
	}

	return words + "."
}

func (c *correcting) commandWords() runWords {
	return runWords{"petiole correct", "measured", "not measured"}
}

func (c *correcting) title(s *session) string {
	return folder.Name(s.workflow.ID)
}

// objectOf is the first object of a type among a photo's.
func objectOf(objects []folder.Object, objectType string) (folder.Object, bool) {
	for _, object := range objects {
		if object.Type == objectType {
			return object, true
		}
	}

	return folder.Object{}, false
}
