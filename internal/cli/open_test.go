package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/folder"
)

// The ticket's done when: after a run, petiole status in its folder names
// it and its counts.
func TestStatusNamesTheFolderAndItsRunsCounts(t *testing.T) {
	b := newBench(t)
	b.photos(6, "")
	b.photo("no-pad.jpg", "cancel")
	b.measure(context.Background())
	batch := ""
	for id := range b.record().Batches {
		batch = id
	}

	b.measureCode = b.command(context.Background(), "status")

	// The folder as the command finds it, by the path it is run in.
	root, _ := folder.FindRoot(".", "")
	b.expect(ExitOK, "Folder     "+root+"\n           leaf_area_v1: 7 photos sent; 6 measured, 1 not measured",
		"Batch      "+batch+"  ended  7 photos: 6 measured, 1 not measured  ended ")
	if strings.Contains(b.stdout.String(), "Sent alone") {
		t.Fatal("photos sent alone where there are none")
	}

	b.measureCode = b.command(context.Background(), "status", "--json")
	var got statusJSON
	if err := json.Unmarshal(b.stdout.Bytes(), &got); err != nil || got.Folder == nil {
		t.Fatalf("%v:\n%s", err, b.stdout.String())
	}
	if f := got.Folder; f.Photos.Sent != 7 || f.Photos.Measured != 6 || len(f.Batches) != 1 || f.Batches[0].ID != batch || f.Batches[0].Counts.Succeeded != 6 || f.Alone != nil {
		t.Fatalf("folder = %+v", got.Folder)
	}
}

// Photos sent alone, by an earlier version or to an API without batches,
// are a run of their own in the status.
func TestStatusSaysThePhotosSentAlone(t *testing.T) {
	b := newBench(t)
	b.api.noBatches = true
	b.photos(3, "")
	b.measure(context.Background())

	b.measureCode = b.command(context.Background(), "status")

	b.expect(ExitOK, "Sent alone  3 photos sent; 3 measured")
}

// A folder inside a measured one is part of it: status and open find the
// measured folder above.
func TestStatusAndOpenFindTheMeasuredFolderAbove(t *testing.T) {
	b := newBench(t)
	b.photo("plot 1/IMG_1.jpg", "")
	b.measure(context.Background())
	t.Chdir(filepath.Join(b.dir, "plot 1"))
	root, found := folder.FindRoot(".", "")
	if !found || filepath.Base(root) != filepath.Base(b.dir) {
		t.Fatalf("the measured folder above is %q", root)
	}

	b.measureCode = b.command(context.Background(), "status")
	b.expect(ExitOK, "Folder     "+root+"\n           leaf_area_v1: 1 photo sent; 1 measured")

	b.measureCode = b.command(context.Background(), "open")
	b.expect(ExitOK, "Opened "+filepath.Join(root, "Petiole")+".")
	if len(b.opened) != 1 || b.opened[0] != filepath.Join(root, "Petiole") {
		t.Fatalf("opened %v", b.opened)
	}
}

func TestOpenSaysWhenNothingWasMeasured(t *testing.T) {
	b := newBench(t)

	b.measureCode = b.command(context.Background(), "open")
	b.expect(ExitFailed, "petiole open: nothing was measured in ", "Run petiole measure there first.")

	b.measureCode = b.command(context.Background(), "status", b.dir)
	b.expect(ExitFailed, "petiole status: nothing was measured in ")
	if len(b.opened) != 0 {
		t.Fatalf("opened %v", b.opened)
	}
}
