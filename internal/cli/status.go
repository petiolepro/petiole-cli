package cli

import (
	"context"
	"errors"
	"fmt"
	"text/tabwriter"

	"github.com/petiolepro/petiole-cli/internal/credentials"
)

// statusJSON is `petiole status --json`.
type statusJSON struct {
	SignedIn  bool             `json:"signedIn"`
	Key       string           `json:"key,omitempty"`
	KeySource string           `json:"keySource,omitempty"`
	API       string           `json:"api"`
	Workflows []statusWorkflow `json:"workflows"`
}

type statusWorkflow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// status says which key is kept and, by asking the API, what it may use.
func status(ctx context.Context, args []string, env Env) int {
	set := flags(env, "status", "status [--json]")
	asJSON := set.Bool("json", false, "print JSON, for a script")
	if !parse(env, set, args) {
		return ExitUsage
	}
	base, account, err := origin(env)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole status:", err)
		return ExitUsage
	}

	key, source, err := env.Store(account).Get()
	if errors.Is(err, credentials.ErrNoKey) {
		if *asJSON {
			writeJSON(env.Stdout, statusJSON{API: base, Workflows: []statusWorkflow{}})
		} else {
			fmt.Fprintln(env.Stdout, "Not signed in. Run `petiole login` with a key from "+KeysPage+".")
		}
		return ExitFailed
	}
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole status: the key kept on this computer could not be read:", err)
		return ExitFailed
	}

	workflows, err := env.Client(base, key).Workflows(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "petiole status: %s is %s.\n", Mask(key), source.Words())
		fmt.Fprintln(env.Stderr, explain(err, base))
		return ExitFailed
	}

	if *asJSON {
		out := statusJSON{SignedIn: true, Key: Mask(key), KeySource: string(source), API: base, Workflows: []statusWorkflow{}}
		for _, workflow := range workflows {
			out.Workflows = append(out.Workflows, statusWorkflow{ID: workflow.ID, Name: workflow.Name})
		}
		writeJSON(env.Stdout, out)
		return ExitOK
	}

	table := tabwriter.NewWriter(env.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(table, "Key\t%s, %s\n", Mask(key), source.Words())
	fmt.Fprintf(table, "API\t%s\n", base)
	if len(workflows) == 0 {
		fmt.Fprintln(table, "Workflows\tnone yet")
	}
	for i, workflow := range workflows {
		label := ""
		if i == 0 {
			label = "Workflows"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\n", label, workflow.ID, workflow.Name)
	}
	table.Flush()

	return ExitOK
}
