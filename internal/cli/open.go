package cli

import (
	"fmt"
	"path/filepath"

	"github.com/petiolepro/petiole-cli/internal/folder"
)

// open opens the folder of results of the measured folder it is run in,
// or of the one given: the table and the marked photos, in the system's
// file manager. A folder inside a measured one opens that one's.
func open(args []string, env Env) int {
	set := flags(env, "open", "open [folder]")
	paths, ok := parseWithArgs(env, set, args, 1)
	if !ok {
		return ExitUsage
	}
	dir := "."
	if len(paths) == 1 {
		dir = paths[0]
	}
	root, found := folder.FindRoot(dir)
	if !found {
		where, _ := filepath.Abs(dir)
		fmt.Fprintf(env.Stderr, "petiole open: nothing was measured in %s, nor in a folder above it. Run petiole measure there first.\n", where)
		return ExitFailed
	}
	results := filepath.Join(root, folder.Out)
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
