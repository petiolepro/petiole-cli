package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/run"
)

// batchPrefix begins every batch's id.
const batchPrefix = "bat_"

// cancelBatches cancels the batches that have not ended of the measured
// folder it is run in, or of the one given, of each workflow or of the
// one given; or the one batch given. q and Ctrl-C stop following a run,
// and the platform goes on with it: this stops the platform. Each batch
// is followed until it is cancelled, as measure follows one: the photos
// that ran keep their results, which are read, and the rest are not run,
// at no cost, and are sent again by the next petiole measure. The table
// is written again.
func cancelBatches(ctx context.Context, env Env, workflow string, args []string) int {
	const name = "petiole cancel"
	if !workflowNamed(env, name, workflow) {
		return ExitUsage
	}
	dir, batch := ".", ""
	if len(args) == 1 {
		_, err := os.Stat(args[0])
		switch {
		case err == nil:
			dir = args[0]
		case strings.HasPrefix(args[0], batchPrefix):
			batch = args[0]
		default:
			fmt.Fprintf(env.Stderr, "%s: no folder nor batch %s.\n", name, args[0])
			return ExitUsage
		}
	}
	client, base, code := signedIn(env, name)
	if client == nil {
		return code
	}
	root, found := folder.FindRoot(dir, workflow)
	if !found && batch != "" {
		return cancelElsewhere(ctx, env, client, base, batch)
	}
	if !found {
		where, _ := filepath.Abs(dir)
		fmt.Fprintf(env.Stderr, "%s: nothing was measured in %s, nor in a folder above it, so nothing is to be cancelled.\n", name, where)
		return ExitFailed
	}
	workflows, err := keyWorkflows(ctx, env, client, base)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %s\n", name, explain(err, base))
		return ExitFailed
	}

	recorded, ok := recordedAs(env, name, root, workflow)
	if !ok {
		return ExitFailed
	}
	code, cancelled, known := ExitOK, 0, false
	for _, id := range recorded {
		record, err := folder.LoadRecord(root, id)
		if err != nil {
			fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
			code = ExitFailed
			continue
		}
		if batch != "" && record.Batches[batch] != nil {
			known = true
			if b := record.Batches[batch]; b.Final() {
				fmt.Fprintf(env.Stdout, "Batch %s has %s: nothing to cancel. %s.\n", batch, finalWords(b.Status), capitalise(run.BatchWords(*b)))
			}
		}
		open := openBatches(record, batch)
		if len(open) == 0 {
			continue
		}
		s := newSession(env, client, base, id)
		if !s.choose(ctx, name, workflows, id) {
			code = ExitFailed
			continue
		}
		s.record = record
		cancelled += len(open)
		code = worse(code, s.cancel(ctx, open))
	}
	switch {
	case batch != "" && !known:
		return cancelElsewhere(ctx, env, client, base, batch)
	case cancelled == 0 && batch == "" && code == ExitOK:
		fmt.Fprintf(env.Stdout, "Nothing to cancel: every batch of %s has ended.\n", root)
	}

	return code
}

// openBatches are the batches of the record that have not ended, by id;
// only the one given, when one is.
func openBatches(record *folder.Record, only string) []string {
	var open []string
	for id, b := range record.Batches {
		if !b.Final() && (only == "" || id == only) {
			open = append(open, id)
		}
	}
	sort.Strings(open)

	return open
}

// cancel follows the session's batches of ids, cancelling them, records
// how each photo ended, and writes the table.
func (s *session) cancel(ctx context.Context, ids []string) int {
	env := s.env
	var err error
	if s.check, err = folder.Scan(s.record.Root(), s.takes); err != nil {
		fmt.Fprintf(env.Stderr, "petiole cancel: the folder could not be read: %v\n", err)
		return ExitFailed
	}
	// Each batch's photos that are still under way are followed; a batch
	// whose photos have all changed since is cancelled all the same. The
	// photos measured whose result is still to be read have it read: what
	// ran keeps its results.
	plan := s.record.Plan(s.check, false, "")
	s.plan = folder.Plan{Collect: plan.Collect}
	for _, follow := range plan.Batches {
		if slices.Contains(ids, follow.ID) {
			s.plan.Batches = append(s.plan.Batches, follow)
		}
	}
	for _, id := range ids {
		if !slices.ContainsFunc(s.plan.Batches, func(f folder.FollowBatch) bool { return f.ID == id }) {
			s.plan.Batches = append(s.plan.Batches, folder.FollowBatch{ID: id})
		}
	}
	s.notSent = append(append([]folder.Left{}, s.check.Left...), plan.Unread...)
	asked := make(chan struct{})
	close(asked)
	s.options.Batches, s.options.Cancel = true, asked

	fmt.Fprintf(env.Stdout, "Cancelling %s of %s, in %s.\n", plural(len(ids), "batch "+ids[0], fmt.Sprintf("%d batches", len(ids))), folder.Name(s.workflow.ID), s.record.Root())
	result := s.execute(ctx, func(event run.Event) {
		if words := batchLine(event); words != "" {
			fmt.Fprintln(env.Stdout, words)
		}
	})
	summary, err := s.finish(result)

	code := ExitOK
	switch {
	case errors.Is(result.Err, context.Canceled):
		fmt.Fprintln(env.Stdout, "Stopped following. The cancellation was asked for, and the platform ends the photos under way: petiole status says when each batch is cancelled.")
		code = ExitAgain
	case result.Err != nil:
		fmt.Fprintln(env.Stderr, "petiole cancel:", stopWords(result.Err, s.base))
		code = ExitFailed
	}
	if notRun := s.notRun(ids); notRun > 0 {
		fmt.Fprintf(env.Stdout, "The %d %s not run cost nothing; petiole measure sends %s again.\n", notRun, plural(notRun, "photo", "photos"), plural(notRun, "it", "them"))
	}
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole cancel:", err)
		return ExitFailed
	}
	printTable(env, summary, s.registry)

	return code
}

// notRun counts the photos of the batches that their cancellation kept
// from running.
func (s *session) notRun(ids []string) int {
	n := 0
	for _, entry := range s.record.Photos {
		if slices.Contains(ids, entry.Batch) && entry.Status == folder.StatusSkipped && entry.Code == folder.CodeBatchCancelled {
			n++
		}
	}

	return n
}

// cancelElsewhere cancels a batch the folder has no record of: one sent
// from another folder, or by another client. Its photos are not this
// folder's, so only the batch is said.
func cancelElsewhere(ctx context.Context, env Env, client *api.Client, base, id string) int {
	batch, err := client.CancelBatch(ctx, id)
	switch {
	case api.Missing(err):
		fmt.Fprintf(env.Stderr, "petiole cancel: the API has no batch %s for this key.\n", id)
		return ExitFailed
	case err != nil:
		fmt.Fprintln(env.Stderr, "petiole cancel:", explain(err, base))
		return ExitFailed
	}
	record := run.BatchRecordOf(batch, 0)
	words := capitalise(run.BatchWords(*record))
	switch {
	case record.Cancelling():
		fmt.Fprintf(env.Stdout, "Batch %s, of no folder measured here, is being cancelled: its photos under way end, and the rest are not run. %s.\n", id, words)
	case batch.Status == folder.BatchCancelled:
		fmt.Fprintf(env.Stdout, "Batch %s, of no folder measured here, is cancelled. %s.\n", id, words)
	default:
		fmt.Fprintf(env.Stdout, "Batch %s, of no folder measured here, has %s: nothing to cancel. %s.\n", id, finalWords(batch.Status), words)
	}

	return ExitOK
}

// finalWords says how a batch that is final came to be.
func finalWords(status string) string {
	switch status {
	case folder.BatchCancelled:
		return "been cancelled"
	case folder.BatchExpired:
		return "expired"
	}

	return "ended"
}
