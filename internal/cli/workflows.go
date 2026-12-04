package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// workflowsJSON is `petiole workflows --json`. A workflow in it is the
// API's, as far as the client reads it, under the API's names.
type workflowsJSON struct {
	Workflows []api.Workflow `json:"workflows"`
}

// descriptionWidth is where a workflow's description is wrapped, beside
// its indent.
const descriptionWidth = 74

// listWorkflows says what the key may use, from the API: each workflow
// with what it takes, the objects its results hold, the version of its
// measurement and its description; or, given an id, that one.
func listWorkflows(ctx context.Context, env Env, asJSON bool, ids []string) int {
	const name = "petiole workflows"
	client, base, code := signedIn(env, name)
	if client == nil {
		return code
	}
	given, err := keyWorkflows(ctx, env, client, base)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %s\n", name, explain(err, base))
		return ExitFailed
	}
	workflows := make([]api.Workflow, len(given))
	for i, workflow := range given {
		workflows[i] = filled(workflow)
	}

	if len(ids) == 1 {
		workflow, found := usable(env, name, workflows, ids[0])
		if !found {
			return ExitFailed
		}
		if asJSON {
			writeJSON(env.Stdout, workflow)
		} else {
			printWorkflow(env.Stdout, workflow)
		}
		return ExitOK
	}

	if asJSON {
		writeJSON(env.Stdout, workflowsJSON{Workflows: workflows})
		return ExitOK
	}
	if len(workflows) == 0 {
		fmt.Fprintf(env.Stdout, "This key may use no workflow. A key's workflows are chosen when it is made, at %s.\n", KeysPage)
		return ExitOK
	}
	for i, workflow := range workflows {
		if i > 0 {
			fmt.Fprintln(env.Stdout)
		}
		printWorkflow(env.Stdout, workflow)
	}

	return ExitOK
}

// usable is the workflow word calls among those the key may use: by its
// name, as leaf_area or leaf-area, or by its id, leaf_area_v1. An id
// calls its own workflow, though its name is another's too. When word
// calls none, or two, that is said on stderr, under name, with those it
// may.
func usable(env Env, name string, workflows []api.Workflow, word string) (api.Workflow, bool) {
	var called []api.Workflow
	var names []string
	for _, workflow := range workflows {
		if workflow.ID == word {
			return workflow, true
		}
		if folder.Calls(word, workflow.ID) {
			called = append(called, workflow)
		}
		if named := folder.Name(workflow.ID); !slices.Contains(names, named) {
			names = append(names, named)
		}
	}
	switch len(called) {
	case 1:
		return called[0], true
	case 0:
		fmt.Fprintf(env.Stderr, "%s: this key may not use %s; it may use %s.\n", name, word, orNothing(names))
	default:
		ids := make([]string, len(called))
		for i, workflow := range called {
			ids[i] = workflow.ID
		}
		fmt.Fprintf(env.Stderr, "%s: %s names %s: give one by its id.\n", name, word, strings.Join(ids, " and "))
	}

	return api.Workflow{}, false
}

// recordedAs are the workflows recorded at root that word calls, by
// their name or their id: every one recorded there when word is "". When
// it calls two, that is said on stderr, under name.
func recordedAs(env Env, name, root, word string) ([]string, bool) {
	recorded := folder.Recorded(root)
	if word == "" {
		return recorded, true
	}
	called := folder.Calling(recorded, word)
	if len(called) > 1 {
		fmt.Fprintf(env.Stderr, "%s: %s names %s, each recorded here: give one by its id.\n", name, word, strings.Join(called, " and "))
		return nil, false
	}

	return called, true
}

// workflowNamed says a --workflow given, or none, may name a folder of
// results, which status and open look in without asking the API. When it
// may not, that is said on stderr, under name.
func workflowNamed(env Env, name, workflow string) bool {
	if workflow == "" || folder.ValidWorkflow(workflow) {
		return true
	}
	fmt.Fprintf(env.Stderr, "%s: %q names no workflow; petiole workflows lists the key's.\n", name, workflow)

	return false
}

// filled is a workflow whose lists are empty, not missing, so that its
// JSON says [] and never null.
func filled(workflow api.Workflow) api.Workflow {
	if workflow.Inputs.MimeTypes == nil {
		workflow.Inputs.MimeTypes = []string{}
	}
	if workflow.ObjectTypes == nil {
		workflow.ObjectTypes = []string{}
	}

	return workflow
}

// printWorkflow writes a workflow for a person: its id and name, what it
// takes, the objects its results hold and the version of its measurement,
// then its description.
func printWorkflow(w io.Writer, workflow api.Workflow) {
	head := folder.Name(workflow.ID)
	if workflow.Name != "" {
		head += "  " + workflow.Name
	}
	fmt.Fprintln(w, head)
	pad := "with or without the calibration pad"
	if workflow.Inputs.RequiresCalibrationPad {
		pad = "with the calibration pad in the photo"
	}
	inputs := workflow.Inputs
	fmt.Fprintf(w, "  %-11s  %s up to %s, %s\n", "Takes", folder.TypeNames(inputs.MimeTypes), folder.Size(inputs.MaxSizeBytes), pad)
	fmt.Fprintf(w, "  %-11s  %s\n", "Objects", orNothing(workflow.ObjectTypes))
	measurement := workflow.ID
	if workflow.AlgorithmVersion != "" {
		measurement += ", version " + workflow.AlgorithmVersion
	}
	fmt.Fprintf(w, "  %-11s  %s\n", "Measurement", measurement)
	if description := strings.TrimSpace(workflow.Description); description != "" {
		fmt.Fprintln(w)
		for _, line := range wrap(description, descriptionWidth) {
			fmt.Fprintln(w, strings.TrimRight("  "+line, " "))
		}
	}
}

// wrap breaks text into lines of at most width characters, at spaces; a
// word longer than width is a line of its own. The text's own line breaks
// are kept.
func wrap(text string, width int) []string {
	var lines []string
	for _, paragraph := range strings.Split(text, "\n") {
		line := ""
		for _, word := range strings.Fields(paragraph) {
			switch {
			case line == "":
				line = word
			case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) <= width:
				line += " " + word
			default:
				lines = append(lines, line)
				line = word
			}
		}
		lines = append(lines, line)
	}

	return lines
}
