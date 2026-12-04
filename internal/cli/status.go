package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/credentials"
	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/run"
)

// statusJSON is `petiole status --json`.
type statusJSON struct {
	SignedIn  bool             `json:"signedIn"`
	Key       string           `json:"key,omitempty"`
	KeySource string           `json:"keySource,omitempty"`
	API       string           `json:"api"`
	Workflows []statusWorkflow `json:"workflows"`
	// Folder is the folder's runs of one workflow, when it has a record:
	// the leaf area's, as in 0.3.0, or the one --workflow names; the
	// first of Folders when it has no record of either.
	Folder *statusFolder `json:"folder,omitempty"`
	// Folders are its runs of each workflow it has a record of, the leaf
	// area's first.
	Folders []statusFolder `json:"folders,omitempty"`
}

// statusFolder is a folder's photos of one workflow by where they stand,
// and its batches.
type statusFolder struct {
	Path     string        `json:"path"`
	Workflow string        `json:"workflow"`
	Photos   statusPhotos  `json:"photos"`
	Batches  []statusBatch `json:"batches"`
	// Alone are the photos sent each as an analysis of its own, not in a
	// batch: by an earlier version, or to an API without batches.
	Alone *statusPhotos `json:"alone,omitempty"`
}

type statusPhotos struct {
	Sent        int `json:"sent"`
	Measured    int `json:"measured"`
	NotMeasured int `json:"notMeasured"`
	UnderWay    int `json:"underWay"`
	Failed      int `json:"failed"`
}

type statusBatch struct {
	ID     string             `json:"id"`
	Status string             `json:"status"`
	Items  int                `json:"items"`
	Counts folder.BatchCounts `json:"counts"`
	Code   string             `json:"code,omitempty"`
	Reason string             `json:"reason,omitempty"`
	Made   string             `json:"createdAt,omitempty"`
	Ended  string             `json:"endedAt,omitempty"`
	// Cancel is when its cancellation was asked for.
	Cancel string `json:"cancelRequestedAt,omitempty"`
}

type statusWorkflow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// status says which key is kept and, by asking the API, what it may use;
// and, in a folder that was measured, where its photos and its batches
// stand, of each workflow, or of the one given.
func status(ctx context.Context, env Env, asJSON bool, workflow string, paths []string) int {
	dir, given := ".", len(paths) == 1
	if given {
		dir = paths[0]
	}
	if !workflowNamed(env, "petiole status", workflow) {
		return ExitUsage
	}
	base, account, err := origin(env)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole status:", err)
		return ExitUsage
	}

	key, source, err := env.Store(account).Get()
	if errors.Is(err, credentials.ErrNoKey) {
		if asJSON {
			writeJSON(env.Stdout, statusJSON{API: base, Workflows: []statusWorkflow{}})
		} else {
			fmt.Fprintln(env.Stdout, "Not signed in. "+signInWords)
		}
		return ExitFailed
	}
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole status: the key kept on this computer could not be read:", err)
		return ExitFailed
	}

	client := env.Client(base, key)
	workflows, err := keyWorkflows(ctx, env, client, base)
	if err != nil {
		fmt.Fprintf(env.Stderr, "petiole status: %s is %s.\n", Mask(key), source.Words())
		fmt.Fprintln(env.Stderr, explain(err, base))
		return ExitFailed
	}

	folders, err := folderStatus(ctx, client, dir, workflow)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole status:", err)
		return ExitFailed
	}
	if len(folders) == 0 && given {
		record := filepath.Join(folder.Out, folder.RecordName)
		what := "nothing was measured"
		if workflow != "" {
			record = filepath.Join(filepath.FromSlash(folder.OutOf(workflow)), folder.RecordName)
			what += " with " + workflow
		}
		fmt.Fprintf(env.Stderr, "petiole status: %s in %s, nor in a folder above it: none has %s.\n", what, dir, record)
		return ExitFailed
	}

	if asJSON {
		out := statusJSON{SignedIn: true, Key: Mask(key), KeySource: string(source), API: base, Workflows: []statusWorkflow{}, Folders: folders}
		if len(folders) > 0 {
			out.Folder = &folders[0]
		}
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
		fmt.Fprintf(table, "%s\t%s\t%s\n", label, folder.Name(workflow.ID), workflow.Name)
	}
	printFolders(table, folders)
	table.Flush()

	return ExitOK
}

// count counts a photo sent by where it stands.
func count(photos *statusPhotos, entry *folder.Entry) {
	photos.Sent++
	switch {
	case entry.Status == folder.StatusSucceeded:
		photos.Measured++
	case entry.Status == folder.StatusCancelled || entry.Status == folder.StatusRefused || (entry.Status == folder.StatusSkipped && entry.Code == folder.CodeBatchStopped):
		photos.NotMeasured++
	case entry.Running():
		photos.UnderWay++
	default:
		photos.Failed++
	}
}

// photoWords says photos by where they stand.
func photoWords(p statusPhotos) string {
	var parts []string
	for _, part := range []struct {
		n     int
		words string
	}{{p.Measured, "measured"}, {p.NotMeasured, "not measured"}, {p.UnderWay, "under way"}, {p.Failed, "failed or not run, for the next run to send"}} {
		if part.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", part.n, part.words))
		}
	}
	return fmt.Sprintf("%d %s sent; %s", p.Sent, plural(p.Sent, "photo", "photos"), strings.Join(parts, ", "))
}

// shownBatches bounds the batches status lists, the newest first.
const shownBatches = 10

// folderStatus is the measured folder dir is in, of each workflow it has
// a record of, or of the one given; none when it has no record.
func folderStatus(ctx context.Context, client *api.Client, dir, workflow string) ([]statusFolder, error) {
	root, found := folder.FindRoot(dir, workflow)
	if !found {
		return nil, nil
	}
	workflows := folder.Calling(folder.Recorded(root), workflow)
	switch {
	case workflow == "":
		workflows = folder.Recorded(root)
	case len(workflows) > 1:
		return nil, fmt.Errorf("%s names %s, each recorded here: give one by its id", workflow, strings.Join(workflows, " and "))
	}
	var folders []statusFolder
	for _, id := range workflows {
		one, err := workflowStatus(ctx, client, root, id)
		if err != nil {
			return nil, err
		}
		folders = append(folders, one)
	}

	return folders, nil
}

// workflowStatus is a folder's photos and batches as its record of a
// workflow has them, each batch that has not ended read again from the
// API.
func workflowStatus(ctx context.Context, client *api.Client, root, workflow string) (statusFolder, error) {
	record, err := folder.LoadRecord(root, workflow)
	if err != nil {
		return statusFolder{}, err
	}
	out := statusFolder{Path: root, Workflow: workflow, Batches: []statusBatch{}}
	alone := statusPhotos{}
	for _, entry := range record.Photos {
		if entry.Analysis == "" && entry.Batch == "" {
			continue
		}
		count(&out.Photos, entry)
		if entry.Batch == "" {
			count(&alone, entry)
		}
	}
	if alone.Sent > 0 {
		out.Alone = &alone
	}
	ids := make([]string, 0, len(record.Batches))
	for id := range record.Batches {
		ids = append(ids, id)
	}
	// Ids are ULIDs: the newest sort last.
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	for i, id := range ids {
		b := *record.Batches[id]
		if i < shownBatches && !b.Final() {
			if live, err := client.Batch(ctx, id); err == nil {
				b = *run.BatchRecordOf(live, b.Items)
			}
		}
		out.Batches = append(out.Batches, statusBatch{ID: id, Status: b.Status, Items: b.Items, Counts: b.Counts, Code: b.Code, Reason: b.Reason, Made: b.CreatedAt, Ended: b.EndedAt, Cancel: b.CancelRequestedAt})
	}

	return out, nil
}

// printFolders says the folder, then where its runs of each workflow
// stand: its photos, its batches, and those sent alone.
func printFolders(table *tabwriter.Writer, folders []statusFolder) {
	for i, where := range folders {
		if i == 0 {
			fmt.Fprintf(table, "Folder\t%s\n", where.Path)
		}
		printFolder(table, where)
	}
}

func printFolder(table *tabwriter.Writer, where statusFolder) {
	fmt.Fprintf(table, "\t%s: %s\n", folder.Name(where.Workflow), photoWords(where.Photos))
	for i, b := range where.Batches {
		if i == shownBatches {
			fmt.Fprintf(table, "\tand %d older\n", len(where.Batches)-shownBatches)
			break
		}
		label := ""
		if i == 0 {
			label = plural(len(where.Batches), "Batch", "Batches")
		}
		when := "made " + utcTime(b.Made)
		if b.Ended != "" {
			when = "ended " + utcTime(b.Ended)
		}
		words := run.BatchWords(folder.BatchRecord{Items: b.Items, Counts: b.Counts})
		if b.Code != "" {
			words += "; stopped: " + codeAndReason(b.Code, b.Reason)
		}
		state := b.Status
		if b.Cancel != "" && b.Ended == "" && state == folder.BatchRunning {
			state = "cancelling"
		}
		fmt.Fprintf(table, "%s\t%s  %s  %s  %s\n", label, b.ID, state, words, when)
	}
	if where.Alone != nil {
		fmt.Fprintf(table, "Sent alone\t%s\n", photoWords(*where.Alone))
	}
}

// utcTime writes an RFC 3339 time as a person reads it, in UTC.
func utcTime(value string) string {
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	return at.UTC().Format("2006-01-02 15:04 UTC")
}
