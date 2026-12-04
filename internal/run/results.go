package run

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// collect reads a measured photo's result: for the leaf area its leaves,
// drawn on it; for any other workflow its objects. It runs on its own
// goroutine and changes nothing of the runner's.
func (r *runner) collect(ctx context.Context, job collect) collected {
	out := collected{collect: job}
	result, err := r.client.AnalysisResult(ctx, job.analysis)
	if err == nil && result.Result != nil {
		out.version = result.Result.AlgorithmVersion
	}
	switch {
	case api.Missing(err):
		out.gone = true
		return out
	case err != nil:
		out.err = err
		return out
	case job.outcome:
		out.code, out.reason = result.Code, result.Reason
		return out
	case !result.Ended || result.Status != folder.StatusSucceeded:
		out.err = fmt.Errorf("the API answered the result of an analysis %s", result.Status)
		return out
	case !r.record.KeepsLeaves():
		out.objects = objectsOf(result.Result)
		return out
	}

	width, height, err := folder.ImageSize(job.path)
	if err != nil {
		out.note = "the photo could not be read here, so its scale is not derived: " + err.Error()
	}
	var outlines []folder.Outline
	out.leaves, outlines = leavesOf(result.Result, width, height)
	if len(outlines) > 0 {
		marked := folder.MarkedName(job.rel)
		if err := folder.DrawMarked(job.path, filepath.Join(r.record.ResultsDir(), filepath.FromSlash(marked)), outlines); err != nil {
			out.note = "its leaves could not be drawn: " + err.Error()
		} else {
			out.marked = marked
		}
	}

	return out
}

// leafProperties are a leaf's properties the table and the drawing take.
type leafProperties struct {
	AreaCM2     *float64         `json:"area_cm2"`
	PerimeterCM *float64         `json:"perimeter_cm"`
	Confidence  *float64         `json:"confidence"`
	BBox        *folder.Box      `json:"bbox"`
	Polygons    [][]folder.Point `json:"polygons"`
}

// leavesOf is a result's leaves, numbered in its order, and their
// outlines. The scale of each is derived from its outline, on a photo of
// width by height pixels: the square root of the outline's area in pixels
// over its area in cm2. Turning a photo upright changes neither.
func leavesOf(manifest *api.ResultManifest, width, height int) ([]folder.Leaf, []folder.Outline) {
	leaves := []folder.Leaf{}
	var outlines []folder.Outline
	if manifest == nil {
		return leaves, nil
	}
	for _, object := range manifest.Objects {
		if object.ObjectType != api.LeafObject {
			continue
		}
		raw, _ := json.Marshal(object.Properties)
		var properties leafProperties
		json.Unmarshal(raw, &properties)

		leaf := folder.Leaf{Leaf: len(leaves) + 1, AreaCM2: properties.AreaCM2, PerimeterCM: properties.PerimeterCM, Confidence: properties.Confidence}
		pixels := 0.0
		for _, polygon := range properties.Polygons {
			if len(polygon) >= 3 {
				pixels += folder.AreaFraction(polygon) * float64(width) * float64(height)
			}
		}
		if properties.AreaCM2 != nil && *properties.AreaCM2 > 0 && pixels > 0 {
			scale := math.Round(math.Sqrt(pixels / *properties.AreaCM2)*100) / 100
			leaf.ScalePxPerCM = &scale
		}
		leaves = append(leaves, leaf)
		outlines = append(outlines, folder.Outline{Number: leaf.Leaf, Polygons: properties.Polygons, Box: properties.BBox})
	}

	return leaves, outlines
}

// objectsOf are a result's objects, in its order, each with those of its
// properties that are a value or a list of values, as they came: the
// outlines and boxes, objects or lists of them, are left out.
func objectsOf(manifest *api.ResultManifest) []folder.Object {
	objects := []folder.Object{}
	if manifest == nil {
		return objects
	}
	for _, object := range manifest.Objects {
		properties := map[string]json.RawMessage{}
		for name, value := range object.Properties {
			if flat(value) {
				properties[name] = value
			}
		}
		objects = append(objects, folder.Object{Type: object.ObjectType, Version: object.ObjectTypeVersion, ID: object.ObjectID, Properties: properties})
	}

	return objects
}

// flat says a JSON value is a number, a string, a boolean, null, or a
// list of those.
func flat(value json.RawMessage) bool {
	trimmed := bytes.TrimSpace(value)
	switch {
	case len(trimmed) == 0 || trimmed[0] == '{':
		return false
	case trimmed[0] != '[':
		return true
	}
	var items []json.RawMessage
	if json.Unmarshal(trimmed, &items) != nil {
		return false
	}
	for _, item := range items {
		if item := bytes.TrimSpace(item); len(item) == 0 || item[0] == '{' || item[0] == '[' {
			return false
		}
	}

	return true
}

// stamp gives a photo whose analysis has ended, measured or not by its
// measurement, the version live in this run, which its result, once
// read, names itself. A photo not run, refused or failed has none.
func (r *runner) stamp(entry *folder.Entry) {
	if (entry.Status == folder.StatusSucceeded || entry.Status == folder.StatusCancelled) && r.opts.Version != "" {
		entry.AlgorithmVersion = r.opts.Version
	}
}

// read records what reading a result got.
func (r *runner) read(ctx context.Context, c collected) {
	entry := r.record.Photos[c.rel]
	if entry == nil || entry.Analysis != c.analysis {
		return
	}
	r.heard(c.err)
	if c.err == nil && c.version != "" && entry.AlgorithmVersion != c.version {
		entry.AlgorithmVersion = c.version
		r.touch()
	}
	switch {
	case c.outcome && c.err != nil && ctx.Err() == nil && !errors.Is(c.err, context.Canceled) && r.tries["outcome "+c.rel] < r.opts.Tries-1:
		r.tries["outcome "+c.rel]++
		r.toCollect = append(r.toCollect, c.collect)
	case c.outcome:
		// The reason in words, when it could be read; the line either way.
		if c.err == nil && c.reason != "" {
			entry.Reason = c.reason
			if entry.Code == "" {
				entry.Code = c.code
			}
			r.touch()
		}
		r.report(Event{Kind: Ended, Rel: c.rel, Entry: *entry})
	case c.gone:
		entry.ResultGone = true
		r.touch()
		r.report(Event{Kind: Measured, Rel: c.rel, Entry: *entry, Reason: "the result is no longer kept: the API keeps one 30 days"})
	case c.err != nil && (ctx.Err() != nil || errors.Is(c.err, context.Canceled)):
		// Stopped: the next run reads it.
	case c.err != nil:
		r.tries["result "+c.rel]++
		if r.tries["result "+c.rel] < r.opts.Tries {
			r.toCollect = append(r.toCollect, c.collect)
			return
		}
		r.report(Event{Kind: Measured, Rel: c.rel, Entry: *entry, Reason: "the result could not be read: " + c.err.Error()})
	case !r.record.KeepsLeaves():
		objects := c.objects
		entry.Objects = &objects
		entry.Note = c.note
		r.touch()
		r.report(Event{Kind: Measured, Rel: c.rel, Entry: *entry})
	default:
		leaves := c.leaves
		entry.Leaves = &leaves
		entry.Marked = c.marked
		entry.Note = c.note
		r.touch()
		r.report(Event{Kind: Measured, Rel: c.rel, Entry: *entry})
	}
}
