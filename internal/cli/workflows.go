package cli

import (
	"context"
	"fmt"
	"io"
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

// usable is the workflow of id among those the key may use. When it is
// not one of them, that is said on stderr, under name, with those it is.
func usable(env Env, name string, workflows []api.Workflow, id string) (api.Workflow, bool) {
	ids := make([]string, 0, len(workflows))
	for _, workflow := range workflows {
		if workflow.ID == id {
			return workflow, true
		}
		ids = append(ids, workflow.ID)
	}
	fmt.Fprintf(env.Stderr, "%s: this key may not use %s; it may use %s.\n", name, id, orNothing(ids))

	return api.Workflow{}, false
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
	head := workflow.ID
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
	if workflow.AlgorithmVersion != "" {
		fmt.Fprintf(w, "  %-11s  version %s\n", "Measurement", workflow.AlgorithmVersion)
	}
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
