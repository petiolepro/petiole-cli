package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// padsJSON is `petiole pads --json`: the registry as the API gives it, as
// far as the client reads it, each pad with the ids of the key's
// workflows that take it.
type padsJSON struct {
	Version int       `json:"version"`
	Pads    []padJSON `json:"pads"`
}

type padJSON struct {
	api.Pad
	Workflows []string `json:"workflows"`
}

// listPads says the calibration pads of the registry: each pad's id and
// name, its markers, its colours, the key's workflows that take it, and
// where to print or buy it; given an id, that pad, with its circles and
// what to check once it is printed.
func listPads(ctx context.Context, env Env, asJSON bool, ids []string) int {
	const name = "petiole pads"
	client, base, code := signedIn(env, name)
	if client == nil {
		return code
	}
	registry, err := client.Pads(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %s\n", name, explain(err, base))
		return ExitFailed
	}
	rememberPads(env, base, registry.Pads)
	workflows, err := keyWorkflows(ctx, env, client, base)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %s\n", name, explain(err, base))
		return ExitFailed
	}

	pads := registry.Pads
	if len(ids) == 1 {
		at := slices.IndexFunc(pads, func(pad api.Pad) bool { return pad.ID == ids[0] })
		if at < 0 {
			known := make([]string, len(pads))
			for i, pad := range pads {
				known[i] = pad.ID
			}
			fmt.Fprintf(env.Stderr, "%s: no pad %s; the pads are %s.\n", name, ids[0], orNothing(known))
			return ExitFailed
		}
		pads = pads[at : at+1]
	}

	if asJSON {
		out := padsJSON{Version: registry.Version, Pads: []padJSON{}}
		for _, pad := range pads {
			out.Pads = append(out.Pads, padJSON{Pad: filledPad(pad), Workflows: takenBy(pad, workflows)})
		}
		if len(ids) == 1 {
			writeJSON(env.Stdout, out.Pads[0])
		} else {
			writeJSON(env.Stdout, out)
		}
		return ExitOK
	}
	for i, pad := range pads {
		if i > 0 {
			fmt.Fprintln(env.Stdout)
		}
		printPad(env.Stdout, pad, takenBy(pad, workflows), len(ids) == 1)
	}
	if len(ids) == 0 && len(pads) > 0 {
		fmt.Fprintln(env.Stdout)
		if slices.ContainsFunc(pads, func(pad api.Pad) bool { return pad.Status == api.PadLegacy }) {
			fmt.Fprintln(env.Stdout, "A legacy pad is "+legacyWords+".")
		}
		fmt.Fprintln(env.Stdout, `Print a pad at 100 %, not "fit to page": petiole pads <id> says how to check its size.`)
	}

	return ExitOK
}

// takenBy are the ids of the key's workflows that take the pad: those
// whose inputs name it among their pads, when it gives what they need. A
// workflow whose inputs do not say its pads, as before the API's 0.12.0,
// takes every pad that gives a scale when it needs a pad.
func takenBy(pad api.Pad, workflows []api.Workflow) []string {
	ids := []string{}
	for _, workflow := range workflows {
		needs := workflow.Inputs.Pad
		switch {
		case needs != nil:
			if !slices.Contains(needs.Designs, pad.ID) || slices.ContainsFunc(needs.Needs, func(need string) bool { return !slices.Contains(pad.Provides, need) }) {
				continue
			}
		case !workflow.Inputs.RequiresCalibrationPad || !slices.Contains(pad.Provides, api.PadScale):
			continue
		}
		ids = append(ids, workflow.ID)
	}

	return ids
}

// filledPad is a pad whose lists are empty, not missing, so that its JSON
// says [] and never null.
func filledPad(pad api.Pad) api.Pad {
	if pad.Markers == nil {
		pad.Markers = []api.PadMarker{}
	}
	if pad.Circles == nil {
		pad.Circles = []api.PadCircle{}
	}
	if pad.Provides == nil {
		pad.Provides = []string{}
	}

	return pad
}

// legacyWords say what a legacy pad is.
const legacyWords = "no longer handed out, and read in a photo as any other"

// printPad writes a pad for a person: its id and name, whether it is
// handed out, its markers and colours, the workflows that take it, and
// where to print or buy it. With details, each circle too, and what to
// check once it is printed. Among the others a legacy pad says so beside
// its name, and the list says once what that is.
func printPad(w io.Writer, pad api.Pad, workflows []string, details bool) {
	line := func(label, text string) { fmt.Fprintf(w, "  %-11s  %s\n", label, text) }
	head := pad.ID
	if pad.Name != "" {
		head += "  " + pad.Name
	}
	legacy := pad.Status == api.PadLegacy
	if legacy && !details {
		head += " (legacy)"
	}
	fmt.Fprintln(w, head)
	if legacy && details {
		line("Status", "legacy: "+legacyWords)
	}
	line("Markers", markerWords(pad.Dictionary))
	line("Colours", colourWords(pad.Circles))
	if details {
		for _, circle := range pad.Circles {
			words := circle.ID + "  " + circle.Label
			if circle.Role == api.PadNeutralRole {
				words += ", a neutral"
			}
			if circle.ReferenceDGCI != nil {
				words += ", DGCI " + strconv.FormatFloat(*circle.ReferenceDGCI, 'f', -1, 64)
			}
			line("", words)
		}
	}
	taken := "none of this key's workflows"
	if len(workflows) > 0 {
		names := make([]string, len(workflows))
		for i, id := range workflows {
			names[i] = folder.Name(id)
		}
		taken = strings.Join(names, ", ")
	}
	line("Taken by", taken)
	if pad.Print != nil {
		for i, sheet := range pad.Print.Sheets {
			label := ""
			if i == 0 {
				label = "Print"
			}
			line(label, sheet.Paper+": "+sheet.URL)
		}
	}
	if pad.StoreURL != "" {
		line("Buy", pad.StoreURL)
	}
	if details && pad.Print != nil {
		fmt.Fprintln(w)
		for _, text := range wrap(printWords(pad), descriptionWidth) {
			fmt.Fprintln(w, "  "+text)
		}
	}
}

// markerWords says the dictionary a pad's markers are printed in.
func markerWords(dictionary string) string {
	switch dictionary {
	case api.PadOriginal:
		return "original ArUco"
	case api.Pad4x4:
		return "ArUco 4×4"
	}

	return dictionary
}

// colourWords says a pad's circles: none, or how many and their colours.
func colourWords(circles []api.PadCircle) string {
	if len(circles) == 0 {
		return "none"
	}
	labels := make([]string, len(circles))
	for i, circle := range circles {
		labels[i] = circle.Label
	}

	return fmt.Sprintf("%d: %s", len(circles), strings.Join(labels, ", "))
}

// printWords is what every print of a pad needs: at 100 %, and its size
// checked with a ruler, on its bar where the sheet has one, else on a
// marker.
func printWords(pad api.Pad) string {
	words := `Print it at 100 %, not "fit to page", then check its size with a ruler: `
	switch {
	case pad.Print.ScaleBarMM != nil:
		mm := strconv.FormatFloat(*pad.Print.ScaleBarMM, 'f', -1, 64)
		words += "its bar must be " + mm + " mm long."
	case len(pad.Markers) > 0:
		mm := strconv.FormatFloat(pad.Markers[0].SideMM, 'f', -1, 64)
		words += "a marker's side must be " + mm + " mm."
	default:
		words += "a pad printed smaller or larger measures every leaf wrong."
	}

	return words
}
