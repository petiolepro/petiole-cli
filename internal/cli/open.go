package cli

import (
	"fmt"
	"path/filepath"

	"github.com/petiolepro/petiole-cli/internal/folder"
)

// open opens the folder of results of the measured folder it is run in,
// or of the one given: the tables and the marked photos, in the system's
// file manager; with a workflow, that workflow's alone. A folder inside a
// measured one opens that one's.
func open(env Env, workflow string, paths []string) int {
	dir := "."
	if len(paths) == 1 {
		dir = paths[0]
	}
	if !workflowNamed(env, "petiole open", workflow) {
		return ExitUsage
	}
	root, found := folder.FindRoot(dir, workflow)
	if !found {
		where, _ := filepath.Abs(dir)
		what := "nothing was measured"
		if workflow != "" {
			what = "nothing was measured with " + workflow
		}
		fmt.Fprintf(env.Stderr, "petiole open: %s in %s, nor in a folder above it. Run petiole measure there first.\n", what, where)
		return ExitFailed
	}
	results := filepath.Join(root, folder.Out)
	if workflow != "" {
		ids, ok := recordedAs(env, "petiole open", root, workflow)
		if !ok {
			return ExitFailed
		}
		results = folder.ResultsDir(root, ids[0])
	}
	if env.Open == nil {
		fmt.Fprintln(env.Stdout, results)
		return ExitOK
	}
	if err := env.Open(results); err != nil {
		fmt.Fprintf(env.Stderr, "petiole open: %s could not be opened: %v\n", results, err)
		return ExitFailed
	}
	fmt.Fprintf(env.Stdout, "Opened %s.\n", results)

	return ExitOK
}
