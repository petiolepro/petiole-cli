package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petiolepro/petiole-cli/internal/folder"
)

// photos writes n photos of the bench's folder, IMG_0000.jpg on, whose
// bytes say how each ends.
func (b *bench) photos(n int, content string) {
	b.t.Helper()
	for i := range n {
		b.photo(fmt.Sprintf("IMG_%04d.jpg", i), content)
	}
}

// waitUntil waits for the fake API to be as ok says.
func (b *bench) waitUntil(ok func(*fakeAPI) bool) {
	b.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		b.api.mu.Lock()
		done := ok(b.api)
		b.api.mu.Unlock()
		if done {
			return
		}
		time.Sleep(time.Millisecond)
	}
	b.t.Fatal("the fake API never came to it")
}

// The ticket's done when: a folder of 300 is measured with the terminal
// closed in between, and petiole status shows it ended.
func TestAFolderOf300IsMeasuredWithTheTerminalClosedInBetween(t *testing.T) {
	b := newBench(t)
	b.photos(300, "")
	// Nothing moves on until the terminal is closed: followed, a batch
	// would otherwise end photos between its start and the closing, as many
	// as a slow runner's reads let it.
	b.api.do(func(f *fakeAPI) { f.paused = true })
	ctx, close := context.WithCancel(context.Background())
	go func() {
		// Closed once the record says the batch started.
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if record, err := folder.LoadRecord(b.dir, folder.LeafArea); err == nil {
				for _, batch := range record.Batches {
					if batch.Status == "running" {
						close()
						return
					}
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()

	b.measureCode = b.measure(ctx)

	b.expect(ExitAgain, "Sending    300 photos in 1 batch of leaf_area; the platform runs them, 10 at a time, whether this goes on or not\n", "  started\n", "Stopped.")
	record := b.record()
	for _, batch := range record.Batches {
		if batch.Status != "running" {
			t.Fatalf("the batch is recorded %s", batch.Status)
		}
	}

	// The platform runs it while the terminal is closed.
	b.api.do(func(f *fakeAPI) { f.paused = false })
	b.api.finishBatches()

	b.measureCode = b.command(context.Background(), "status")
	b.expect(ExitOK, "Folder", "300 photos sent; 300 under way", "Batch", "ended", "300 photos: 300 measured")

	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "300  still under way from an earlier run: followed, not sent again", "Following  1 batch of an earlier run",
		"ended: 300 measured", "results.csv\n           300 photos measured, 300 leaves\n")
	if len(b.api.batches) != 1 {
		t.Fatalf("%d batches were made", len(b.api.batches))
	}
	for file, count := range b.api.madeFor() {
		if count != 1 {
			t.Errorf("%s was made %d analyses of", file, count)
		}
	}
	b.measureCode = b.command(context.Background(), "status", "--json")
	if b.measureCode != ExitOK || !strings.Contains(b.stdout.String(), `"measured": 300`) || !strings.Contains(b.stdout.String(), `"status": "ended"`) {
		t.Fatalf("status --json:\n%s", b.output())
	}
}

// A run stopped while it puts its photos leaves its batch uploading: the
// next run puts the rest to the same batch, and starts it.
func TestUploadsCutShortAreFinishedByTheNextRun(t *testing.T) {
	b := newBench(t)
	b.photos(40, "")
	// The fake holds the 11th PUT and those after it until the run stops,
	// so the run is cut short at 10 however fast the machine.
	b.api.do(func(f *fakeAPI) { f.holdPutsAt = 10 })
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		b.waitUntil(func(f *fakeAPI) bool { return f.puts >= 10 })
		stop()
	}()

	b.measureCode = b.measure(ctx)

	if b.measureCode != ExitAgain || b.api.batchStatuses()[0] != "uploading" {
		t.Fatalf("exit %d, batches %v:\n%s", b.measureCode, b.api.batchStatuses(), b.output())
	}
	// Its batch has not started: nothing of it runs, and the run says so.
	b.expect(ExitAgain, "Stopped.", "40 photos wait in a batch that has not started, and runs nothing until the next run starts it: run `petiole measure` again within a day of its making")
	if strings.Contains(b.stdout.String(), "go on running") {
		t.Errorf("a batch not started was said to run:\n%s", b.output())
	}
	put := b.api.puts
	b.api.do(func(f *fakeAPI) { f.holdPutsAt = 0 })

	b.measureCode = b.measure(context.Background())

	b.expect(ExitOK, "40  still under way from an earlier run", "Batch      bat_00000000000000000000000001  started\n", "results.csv\n           40 photos measured, 40 leaves\n")
	if len(b.api.batches) != 1 || b.api.puts != 40 || put != 10 {
		t.Fatalf("%d batches, %d photos put (%d before)", len(b.api.batches), b.api.puts, put)
	}
}

func TestMoreThan1000PhotosAreSeveralBatches(t *testing.T) {
	b := newBench(t)
	b.photos(1001, "")

	b.measureCode = b.measure(context.Background(), "--plain")

	b.expect(ExitOK, "Sending    1001 photos in 2 batches of leaf_area", "ended: 1000 measured", "ended: 1 measured",
		"results.csv\n           1001 photos measured, 1001 leaves\n")
	if statuses := b.api.batchStatuses(); !slices.Equal(statuses, []string{"ended", "ended"}) {
		t.Fatalf("batches %v", statuses)
	}
}

// A batch whose first photos cannot be measured stops, and what it did not
// run costs nothing: those photos are sent again only when asked.
func TestABatchThatStopsLeavesTheRestForAgain(t *testing.T) {
	b := newBench(t)
	b.photos(80, "cancel")

	b.measureCode = b.measure(context.Background())

	b.expect(ExitFailed, "stopped, as more than half of its first 50 photos could not be measured: The photos do not show the calibration pad (no_markers)",
		"--again sends them", "not run, as its batch stopped; --again sends it")
	record := b.record()
	stopped := 0
	for _, entry := range record.Photos {
		if entry.Status == folder.StatusSkipped && entry.Code == folder.CodeBatchStopped {
			stopped++
		}
	}
	if stopped == 0 || stopped >= 80 {
		t.Fatalf("%d photos were stopped", stopped)
	}
	table, _ := os.ReadFile(filepath.Join(b.dir, "Petiole", "results.csv"))
	if !strings.Contains(string(table), "batch_stopped: the batch stopped, as more than half of its first photos could not be measured (The photos do not show the calibration pad.); petiole measure --again sends it") {
		t.Fatalf("the table:\n%s", table)
	}

	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, fmt.Sprintf("%d  not run, as a batch stopped before them: --again sends them", stopped), "Sending    nothing: no photo is new\n")

	b.measureCode = b.measure(context.Background(), "--again")
	b.expect(ExitOK, fmt.Sprintf("%d  to send", stopped))
	if len(b.api.batches) != 2 {
		t.Fatalf("%d batches", len(b.api.batches))
	}
}

// A photo the storage would not take is not run, at no cost, and the next
// run sends it again.
func TestAPhotoThatDidNotReachItsBatchIsSentAgain(t *testing.T) {
	b := newBench(t)
	b.photos(5, "")
	b.api.failPuts = map[string]bool{"IMG_0003.jpg": true}

	b.measureCode = b.measure(context.Background())

	b.expect(ExitAgain, "IMG_0003.jpg  not run: the photo did not reach its batch; the next run sends it again", "ended: 4 measured, 1 not run",
		"photo_missing")

	b.api.failPuts = nil
	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "1  to send", "4  measured before", "results.csv\n           5 photos measured, 5 leaves\n")
}

// When the organisation's batch photos of the day are used up, the batch
// waits, its photos put: the next run starts it, and makes no other.
func TestABatchThatCannotStartTodayWaits(t *testing.T) {
	b := newBench(t)
	b.photos(5, "")
	b.api.batchQuota = 3

	b.measureCode = b.measure(context.Background())

	b.expect(ExitAgain, "The day's analyses are used up: The organisation has started its batch photos of today, UTC. The batch waits, its photos uploaded: run petiole measure again after midnight UTC")
	if statuses := b.api.batchStatuses(); !slices.Equal(statuses, []string{"uploading"}) || b.api.puts != 5 {
		t.Fatalf("batches %v, %d put", statuses, b.api.puts)
	}

	b.api.batchQuota = 5000
	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "Batch      bat_00000000000000000000000001  started\n", "results.csv\n           5 photos measured, 5 leaves\n")
	if len(b.api.batches) != 1 || b.api.puts != 5 {
		t.Fatalf("%d batches, %d put", len(b.api.batches), b.api.puts)
	}
}

// A path longer than a batch's item takes as its name is measured too,
// and recorded and tabled by its path.
func TestAPhotoDeepInFoldersIsMeasuredInABatch(t *testing.T) {
	b := newBench(t)
	deep := strings.Repeat("a folder of photos taken in May/", 6) + "IMG_0001.jpg"
	b.photo(deep, "")
	b.photo(strings.Repeat("a folder of photos taken in May/", 6)+"IMG_0002.jpg", "")

	b.measureCode = b.measure(context.Background())

	b.expect(ExitOK, "results.csv\n           2 photos measured, 2 leaves\n")
	if entry := b.record().Photos[deep]; entry == nil || entry.Status != folder.StatusSucceeded || entry.Leaves == nil {
		t.Fatalf("the deep photo is recorded %+v", entry)
	}
}

// An API that has batches and cannot say so for a moment is not taken
// for one without them: nothing is sent alone, against the day's
// analyses, and the command says what the API answered.
func TestAnAPIThatCannotSayItHasBatchesIsSentNothing(t *testing.T) {
	b := newBench(t)
	b.photos(3, "")
	b.api.batchesDown = true

	b.measureCode = b.measure(context.Background())

	b.expect(ExitFailed, "petiole measure: The API answered 503 service_unavailable: Try again in a moment.")
	if len(b.api.analyses) != 0 || len(b.api.batches) != 0 || b.api.puts != 0 {
		t.Fatalf("%d analyses, %d batches, %d photos put", len(b.api.analyses), len(b.api.batches), b.api.puts)
	}
	if _, err := os.Stat(folder.RecordPath(b.dir, folder.LeafArea)); !os.IsNotExist(err) {
		t.Fatalf("a record was written of a run that sent nothing: %v", err)
	}

	b.api.batchesDown = false
	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "Sending    3 photos in 1 batch of leaf_area", "results.csv\n           3 photos measured, 3 leaves\n")
}

// A folder sent with a key of another organisation: this key's API has
// not its batch. The run stops and says what to do, sends nothing in its
// place, and keeps the record for the key that made the batch.
func TestAFolderSentWithAnotherOrganisationsKeyIsNotFollowedNorSentAgain(t *testing.T) {
	b := newBench(t)
	b.photos(5, "")
	b.api.batchQuota = 0
	b.measureCode = b.measure(context.Background())
	if statuses := b.api.batchStatuses(); b.measureCode != ExitAgain || !slices.Equal(statuses, []string{"uploading"}) {
		t.Fatalf("exit %d, batches %v:\n%s", b.measureCode, statuses, b.output())
	}
	before, err := os.ReadFile(folder.RecordPath(b.dir, folder.LeafArea))
	if err != nil {
		t.Fatal(err)
	}
	// The other organisation's API: it has none of this folder's batches.
	b.api.do(func(f *fakeAPI) { f.batches, f.batchQuota, f.puts = map[string]*fakeBatch{}, 5000, 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	b.measureCode = b.measure(ctx)

	if ctx.Err() != nil {
		t.Fatalf("the run never ended:\n%s", b.output())
	}
	b.expect(ExitFailed, "petiole measure: the API has no batch bat_00000000000000000000000001 for this key: the folder was sent with a key of another organisation.",
		"or move "+folder.RecordPath(b.dir, folder.LeafArea)+" away")
	if len(b.api.batches) != 0 || b.api.puts != 0 || len(b.api.analyses) != 0 {
		t.Fatalf("%d batches made, %d photos put, %d analyses", len(b.api.batches), b.api.puts, len(b.api.analyses))
	}
	if after, _ := os.ReadFile(folder.RecordPath(b.dir, folder.LeafArea)); string(after) != string(before) {
		t.Fatalf("the record changed:\n%s", after)
	}
}
