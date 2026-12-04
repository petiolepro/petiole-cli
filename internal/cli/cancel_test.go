package cli

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/folder"
)

// The ticket's "done when": a folder of 300 cancelled once 50 have ended.
// status says the batch cancelled, with what was measured and what was
// not run, and the next petiole measure sends the rest and none twice.
// The run is stopped with 45 ended and 5 under way, which end after the
// cancel is asked for: 50 measured.
func TestAFolderOf300CancelledOnce50HaveEnded(t *testing.T) {
	b := newBench(t)
	b.photos(300, "")
	b.api.do(func(f *fakeAPI) { f.pauseAfter = 45 })
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		b.waitUntil(func(f *fakeAPI) bool { return f.paused })
		stop()
	}()
	b.measureCode = b.measure(ctx)
	b.expect(ExitFailed, "Stopped.")

	// A run stopped may leave measured photos whose results it had not
	// read yet; how many depends on when it stopped. Five are made so,
	// whatever the timing: cancel must read them, as what ran keeps its
	// results.
	unread := b.record()
	var forgotten []string
	for rel, entry := range unread.Photos {
		if entry.Status == folder.StatusSucceeded && len(forgotten) < 5 {
			entry.Leaves, entry.Marked = nil, ""
			forgotten = append(forgotten, rel)
		}
	}
	if len(forgotten) != 5 {
		t.Fatalf("%d photos were measured before the stop", len(forgotten))
	}
	if err := unread.Save(); err != nil {
		t.Fatal(err)
	}

	// Stopped following, the batch goes on on the platform: cancel stops
	// it there. Its photos under way end; the rest are not run.
	b.api.do(func(f *fakeAPI) { f.paused, f.pauseAfter = false, 0 })
	b.measureCode = b.command(context.Background(), "cancel")

	var batch string
	for id := range b.record().Batches {
		batch = id
	}
	b.expect(ExitOK, "Cancelling batch "+batch+" of leaf_area_v1, in "+b.dir+".",
		"Batch "+batch+": cancelling. Its photos under way end; the rest are not run, at no cost.",
		"Batch "+batch+" was cancelled: 300 photos: ")
	measured, notRun := cancelledCounts(t, b.stdout.String())
	if measured != 50 || notRun != 250 {
		t.Fatalf("%d measured and %d not run:\n%s", measured, notRun, b.output())
	}
	b.expect(ExitOK, fmt.Sprintf("The %d photos not run cost nothing; petiole measure sends them again.", notRun),
		fmt.Sprintf("results.csv: %d photos measured, %d leaves; %d not measured: %d batch_cancelled.", measured, measured, notRun, notRun))
	record := b.record()
	if b := record.Batches[batch]; b.Status != folder.BatchCancelled || b.CancelRequestedAt == "" {
		t.Fatalf("the batch is recorded %+v", b)
	}
	skipped := 0
	for _, entry := range record.Photos {
		switch {
		case entry.Status == folder.StatusSkipped && entry.Code == folder.CodeBatchCancelled:
			skipped++
		case entry.Status == folder.StatusSucceeded && entry.Leaves == nil:
			t.Errorf("a photo measured before the cancel has no result read: %+v", entry)
		case entry.Status != folder.StatusSucceeded:
			t.Errorf("a photo is %s after the cancel", entry.Status)
		}
	}
	if skipped != notRun {
		t.Errorf("%d photos are recorded not run, and %d were said", skipped, notRun)
	}
	for _, rel := range forgotten {
		if entry := record.Photos[rel]; entry.Leaves == nil || len(*entry.Leaves) != 1 {
			t.Errorf("%s, measured before the stop, has not its result read by cancel: %+v", rel, entry)
		}
	}

	b.measureCode = b.command(context.Background(), "status")
	b.expect(ExitOK, fmt.Sprintf("leaf_area_v1: 300 photos sent; %d measured, %d failed or not run, for the next run to send", measured, notRun),
		fmt.Sprintf("Batch      %s  cancelled  300 photos: %d measured, %d not run", batch, measured, notRun))

	// Cancelled again, nothing is: a cancel can be repeated.
	b.measureCode = b.command(context.Background(), "cancel")
	b.expect(ExitOK, "Nothing to cancel: every batch of "+b.dir+" has ended.")

	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, fmt.Sprintf("Sending %d photos in 1 batch of leaf_area_v1", notRun), "results.csv: 300 photos measured, 300 leaves.")
	for file, made := range b.api.madeFor() {
		if made != 1 {
			t.Errorf("%s was made %d analyses of", file, made)
		}
	}
}

var cancelledLine = regexp.MustCompile(`was cancelled: 300 photos: (\d+) measured, (\d+) not run\.`)

func cancelledCounts(t *testing.T, output string) (int, int) {
	t.Helper()
	match := cancelledLine.FindStringSubmatch(output)
	if match == nil {
		t.Fatalf("no batch was said cancelled:\n%s", output)
	}
	measured, _ := strconv.Atoi(match[1])
	notRun, _ := strconv.Atoi(match[2])

	return measured, notRun
}

// A batch that has not started, as one the day's quota kept from
// starting, is cancelled at once: none of its photos ran, and the next
// run sends them all in a new batch.
func TestABatchNotStartedIsCancelledAtOnce(t *testing.T) {
	b := newBench(t)
	b.photos(3, "")
	b.api.do(func(f *fakeAPI) { f.batchQuota = 0 })
	b.measureCode = b.measure(context.Background())
	b.expect(ExitFailed, "The day's analyses are used up")

	b.measureCode = b.command(context.Background(), "cancel")

	b.expect(ExitOK, "was cancelled: 3 photos: 3 not run.", "The 3 photos not run cost nothing; petiole measure sends them again.")
	if strings.Contains(b.stdout.String(), ": cancelling.") {
		t.Errorf("a batch cancelled at once was said to be cancelling:\n%s", b.output())
	}
	if b.api.puts != 3 {
		t.Errorf("%d photos were put; cancelling a batch put none", b.api.puts)
	}
	b.api.do(func(f *fakeAPI) { f.batchQuota = 5000 })
	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "Sending 3 photos in 1 batch of leaf_area_v1", "3 photos measured")
	if len(b.api.batches) != 2 {
		t.Errorf("%d batches were made", len(b.api.batches))
	}
}

// One batch given is cancelled, of this folder's or not; one the API has
// not is said so.
func TestABatchIsCancelledByItsID(t *testing.T) {
	b := newBench(t)
	b.photos(3, "")
	b.api.do(func(f *fakeAPI) { f.batchQuota = 0 })
	b.measure(context.Background())
	var batch string
	for id := range b.record().Batches {
		batch = id
	}

	b.measureCode = b.command(context.Background(), "cancel", batch)
	b.expect(ExitOK, "Batch "+batch+" was cancelled: 3 photos: 3 not run.")

	b.measureCode = b.command(context.Background(), "cancel", batch)
	b.expect(ExitOK, "Batch "+batch+" has been cancelled: nothing to cancel. 3 photos: 3 not run.")

	b.measureCode = b.command(context.Background(), "cancel", "bat_00000000000000000000000099")
	b.expect(ExitFailed, "petiole cancel: the API has no batch bat_00000000000000000000000099 for this key.")

	// From a folder never measured, the batch is cancelled all the same,
	// and said to be of no folder here.
	elsewhere := t.TempDir()
	t.Chdir(elsewhere)
	b.measureCode = b.command(context.Background(), "cancel", batch)
	b.expect(ExitOK, "Batch "+batch+", of no folder measured here, is cancelled. 3 photos: 3 not run.")
	b.measureCode = b.command(context.Background(), "cancel")
	b.expect(ExitFailed, "nothing was measured in "+elsewhere+", nor in a folder above it, so nothing is to be cancelled.")
	b.measureCode = b.command(context.Background(), "cancel", "no-such-folder")
	b.expect(ExitUsage, "petiole cancel: no folder nor batch no-such-folder.")
}

// In the live view, c asks and c again cancels; any other key between
// takes the question back.
func TestTheLiveViewCancelsOnCTwice(t *testing.T) {
	b := newBench(t)
	b.photos(30, "")
	b.api.do(func(f *fakeAPI) { f.pauseAfter = 5 })
	b.screen = newFakeScreen(t, 100, 30)
	exit := make(chan int)
	go func() { exit <- b.measure(context.Background()) }()
	b.waitUntil(func(f *fakeAPI) bool { return f.paused })

	b.screen.press('c')
	b.screen.waitFor("c again cancels this run's batches on the platform")
	b.screen.press('f')
	b.screen.press('f')
	b.screen.press('c')
	b.screen.waitFor("c again cancels")
	if b.api.batchStatuses()[0] != "running" {
		t.Fatal("a batch was cancelled on one c")
	}
	b.screen.press('c')
	b.screen.waitFor("Cancelling: nothing more is sent")
	b.waitUntil(func(f *fakeAPI) bool {
		for _, batch := range f.batches {
			return batch.cancelRequestedAt != ""
		}
		return false
	})
	b.api.do(func(f *fakeAPI) { f.paused, f.pauseAfter = false, 0 })

	b.measureCode = <-exit
	b.expect(ExitFailed, "Cancelled the batch on the platform: bat_", "not run", "The next run sends again the photos that failed or were not sent.")
	if got := b.api.batchStatuses(); len(got) != 1 || got[0] != "cancelled" {
		t.Errorf("the batches are %v", got)
	}
}
