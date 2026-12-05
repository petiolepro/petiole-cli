package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/credentials"
	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/run"
)

// bench is a folder of photos, the command, and a fake of the API.
type bench struct {
	t      *testing.T
	api    *fakeAPI
	dir    string
	stdout bytes.Buffer
	stderr bytes.Buffer
	// measureCode is the last run's exit code.
	measureCode int
	// screen, when not nil, is the terminal of the live view.
	screen *fakeScreen
	// opened are the folders opened.
	opened []string
	// noKey: no key is kept.
	noKey bool
}

func newBench(t *testing.T) *bench {
	t.Helper()
	b := &bench{t: t, api: newFakeAPI(t), dir: t.TempDir()}
	// The command measures the folder it is run in.
	t.Chdir(b.dir)
	return b
}

func (b *bench) measure(ctx context.Context, args ...string) int {
	b.t.Helper()
	return b.command(ctx, append([]string{"measure"}, args...)...)
}

// command runs petiole with args, in the bench's folder.
func (b *bench) command(ctx context.Context, args ...string) int {
	b.t.Helper()
	b.stdout.Reset()
	b.stderr.Reset()
	getenv := func(name string) string {
		switch {
		case name == EnvAPI:
			return b.api.server.URL
		case name == credentials.EnvKey && !b.noKey:
			return testKey
		}
		return ""
	}
	env := Env{
		Stdin:  strings.NewReader(""),
		Stdout: &b.stdout,
		Stderr: &b.stderr,
		Getenv: getenv,
		Store: func(account string) *credentials.Store {
			return &credentials.Store{Account: account, Dir: b.t.TempDir(), Ring: &memoryRing{secrets: map[string]string{}}, Getenv: getenv}
		},
		Client: func(origin, key string) *api.Client {
			return &api.Client{BaseURL: origin, Key: key, UserAgent: "petiole-cli/test", Sleep: func(time.Duration) {}}
		},
		Run: func(workflow string) run.Options {
			options := run.Defaults(workflow)
			options.Poll = 2 * time.Millisecond
			options.Lag = 20 * time.Millisecond
			options.Lost = 10 * time.Second
			options.ItemScan = 5 * time.Millisecond
			return options
		},
		Open: func(dir string) error {
			b.opened = append(b.opened, dir)
			return nil
		},
	}
	if b.screen != nil {
		env.Screen = b.screen
	}

	return Run(ctx, args, env)
}

func (b *bench) output() string {
	return b.stdout.String() + b.stderr.String()
}

// photo writes a JPEG of the folder, whose bytes say how it ends.
func (b *bench) photo(rel, content string) {
	b.t.Helper()
	b.file(rel, "\xff\xd8\xff\xe0"+rel+" "+content)
}

func (b *bench) file(rel, content string) {
	b.t.Helper()
	path := filepath.Join(b.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) record() *folder.Record {
	b.t.Helper()
	record, err := folder.LoadRecord(b.dir, folder.LeafArea)
	if err != nil {
		b.t.Fatal(err)
	}
	return record
}

func (b *bench) expect(code int, want ...string) {
	b.t.Helper()
	if got := b.measureCode; got != code {
		b.t.Errorf("exit %d, want %d", got, code)
	}
	for _, line := range want {
		if !strings.Contains(b.output(), line) {
			b.t.Errorf("the output lacks %q", line)
		}
	}
	if b.t.Failed() {
		b.t.Fatalf("output:\n%s", b.output())
	}
}

// The ticket's done when: a folder of 100 photos runs to its end, and a
// second run with five photos added sends five; in batches, and, as an
// API without them takes them, alone.
func TestMeasureAFolderOf100ThenFiveMore(t *testing.T) {
	for _, alone := range []bool{false, true} {
		t.Run(map[bool]string{false: "in batches", true: "alone"}[alone], func(t *testing.T) {
			b := newBench(t)
			b.api.noBatches = alone
			for i := range 100 {
				b.photo(fmt.Sprintf("plot %d/IMG_%04d.jpg", i%4+1, i), "")
			}
			sending := "Sending    100 photos in 1 batch of leaf_area; the platform runs them, 10 at a time, whether this goes on or not\n"
			if alone {
				sending = "Sending    100 photos as analyses of leaf_area, up to 8 at a time\n"
			}

			b.measureCode = b.measure(context.Background())

			b.expect(ExitOK, "100  to send", sending, "                     leaves  area cm²\n  plot ", "Done       100 sent: 100 measured")
			if rows := strings.Count(b.stdout.String(), ".jpg       1      10.0"); rows != 100 {
				t.Errorf("%d photos have a line of their leaves", rows)
			}
			if made := b.api.madeFor(); len(made) != 100 {
				t.Fatalf("%d photos were made analyses of", len(made))
			}
			if alone && b.api.maxRunning > 8 {
				t.Fatalf("%d analyses ran at once", b.api.maxRunning)
			}
			record := b.record()
			if len(record.Photos) != 100 || record.Photos["plot 1/IMG_0000.jpg"].Status != folder.StatusSucceeded || record.API != b.api.server.URL || record.Workflow != folder.LeafArea {
				t.Fatalf("the record holds %d photos: %+v", len(record.Photos), record.Photos["plot 1/IMG_0000.jpg"])
			}

			for i := 100; i < 105; i++ {
				b.photo(fmt.Sprintf("plot 5/IMG_%04d.jpg", i), "")
			}
			before := len(b.api.madeFor())

			b.measureCode = b.measure(context.Background())

			b.expect(ExitOK, "5  to send", "100  measured before", "Done       5 sent: 5 measured")
			if sent := len(b.api.madeFor()) - before; sent != 5 {
				t.Fatalf("the second run sent %d photos", sent)
			}
			for file, count := range b.api.madeFor() {
				if count != 1 {
					t.Errorf("%s was made %d analyses of", file, count)
				}
			}

			b.measureCode = b.measure(context.Background())
			b.expect(ExitOK, "105  measured before", "Sending    nothing: no photo is new\n")
		})
	}
}

func TestTheCheckSaysWhatIsNotSentAndWhy(t *testing.T) {
	b := newBench(t)
	b.photo("good.jpg", "")
	b.file("good.png", "\x89PNG\r\n\x1a\nimage")
	b.file("IMG_0001.HEIC", "\x00\x00\x00\x18ftypheic\x00\x00\x00\x00")
	b.file("scan.tif", "II*\x00tiff")
	b.file("big.jpg", "\xff\xd8\xff"+strings.Repeat("x", 2<<20))
	b.file("notes.jpg", "these are notes")
	b.file("empty.png", "")
	b.file("notes.txt", "these are notes")
	b.file("data.csv", "a,b")
	b.photo(".hidden.jpg", "")
	b.photo(".thumbnails/a.jpg", "")
	b.photo("Petiole/marked/good.jpg", "")
	b.photo("inner/Petiole/sent-before.jpg", "")

	b.measureCode = b.measure(context.Background(), "--dry-run")

	b.expect(ExitOK,
		"Workflow   leaf_area, which takes JPEG and PNG up to 1 MB\n",
		"2  to send",
		"5  not sent\n",
		"IMG_0001.HEIC  HEIC; leaf_area takes JPEG and PNG",
		"scan.tif       TIFF; leaf_area takes JPEG and PNG",
		"big.jpg        2 MB; leaf_area takes up to 1 MB",
		"notes.jpg      its content is no image the API knows, whatever its name; leaf_area takes JPEG and PNG",
		"empty.png      empty",
		"2  other files, which are no images: left alone",
		"Today      0 analyses made, 5,000 left of the 5,000 batch photos a day (UTC; the platform's default)\n",
		"Dry run    nothing was sent; a run would send 2 photos in 1 batch of leaf_area\n",
	)
	if b.api.posts != 0 {
		t.Fatalf("a dry run sent %d photos", b.api.posts)
	}
	if _, err := os.Stat(filepath.Join(b.dir, "Petiole", "sent.json")); err == nil {
		t.Fatal("a dry run wrote a record")
	}
}

func TestASecondRunSendsTheChangedAndTheFailedOnly(t *testing.T) {
	b := newBench(t)
	// Photos sent alone, as an API without batches takes them.
	b.api.noBatches = true
	b.photo("measured.jpg", "")
	b.photo("changed.jpg", "")
	b.photo("no-pad.jpg", "cancel")
	b.photo("failed.jpg", "fail")
	b.photo("refused.jpg", "refuse")

	b.measureCode = b.measure(context.Background())

	b.expect(ExitAgain,
		"no-pad.jpg    not measured: Why: no_markers (no_markers)",
		"failed.jpg    failed: Why: model_unavailable (model_unavailable); the next run sends it again",
		"refused.jpg   refused by the API: The image is of no type the API knows, and leaf_area_v1 takes image/jpeg, image/png (image_type_not_allowed)",
		"Done       4 sent: 2 measured, 1 not measured, 1 failed, 1 refused",
		"The next run sends again the photos that failed or were not sent.",
	)

	b.photo("changed.jpg", "changed")
	b.measureCode = b.measure(context.Background())

	b.expect(ExitAgain, "2  to send", "1  measured before", "2  not measured before, and not sent again: the same photo would end the same way", "Done       2 sent: 1 measured, 1 failed")
	made := b.api.madeFor()
	if made["changed.jpg"] != 2 || made["failed.jpg"] != 2 || made["measured.jpg"] != 1 || made["no-pad.jpg"] != 1 || made["refused.jpg"] != 0 {
		t.Fatalf("analyses made of each photo: %v", made)
	}
	if entry := b.record().Photos["failed.jpg"]; entry.Attempt != 2 || entry.Status != folder.StatusFailed {
		t.Fatalf("failed.jpg is recorded as %+v", entry)
	}
}

func TestOnlyWhatIsLeftOfTheDayIsSent(t *testing.T) {
	b := newBench(t)
	// Photos sent alone, as an API without batches takes them.
	b.api.noBatches = true
	for i := range 10 {
		b.photo(fmt.Sprintf("IMG_%d.jpg", i), "")
	}
	b.api.do(func(f *fakeAPI) { f.used = 496 })

	b.measureCode = b.measure(context.Background())

	b.expect(ExitAgain,
		"10  to send",
		"Today      496 analyses made, 4 left of the 500 analyses a day (UTC; the platform's default)\n",
		"6 photos wait for a run after midnight UTC, in ",
		"say how many with --daily-limit.",
		"Done       4 sent: 4 measured",
	)

	b.api.do(func(f *fakeAPI) { f.quota = 2000 })
	b.measureCode = b.measure(context.Background(), "--daily-limit", "2000", "--limit", "5")

	// What --limit holds, the next run sends: a run to go on with.
	b.expect(ExitAgain, "6  to send", "1 photo waits for the next run, as --limit says.", "Done       5 sent: 5 measured")
}

func TestAQuotaUsedUpByOthersStopsTheSending(t *testing.T) {
	b := newBench(t)
	// Photos sent alone, as an API without batches takes them.
	b.api.noBatches = true
	for i := range 10 {
		b.photo(fmt.Sprintf("IMG_%d.jpg", i), "")
	}
	// The organisation's other keys have used the day, which this key
	// cannot see.
	b.api.do(func(f *fakeAPI) { f.quota = 3 })

	b.measureCode = b.measure(context.Background())

	b.expect(ExitAgain, "So far     3 sent: 3 measured", "The day's analyses are used up: The organisation has made its analyses of today, UTC. 7 photos were not sent; run again after midnight UTC")
	if len(b.api.madeFor()) != 3 || len(b.record().Photos) != 3 {
		t.Fatalf("%d analyses made, %d recorded", len(b.api.madeFor()), len(b.record().Photos))
	}

	b.api.do(func(f *fakeAPI) { f.quota = 500 })
	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "7  to send", "3  measured before", "Done       7 sent: 7 measured")
}

func TestTheCapOnAnalysesAtOnceIsWaitedOut(t *testing.T) {
	b := newBench(t)
	// Photos sent alone, as an API without batches takes them.
	b.api.noBatches = true
	for i := range 6 {
		b.photo(fmt.Sprintf("IMG_%d.jpg", i), "")
	}
	// Eight of the organisation's ten run already, for its other keys.
	b.api.do(func(f *fakeAPI) { f.others = 8 })

	b.measureCode = b.measure(context.Background())

	b.expect(ExitOK, "Done       6 sent: 6 measured")
	if b.api.maxRunning > 10 {
		t.Fatalf("%d analyses ran at once, of a cap of 10", b.api.maxRunning)
	}
}

// Stopped while its analyses run, a run leaves them to the next, which
// follows them and sends none of them again.
func TestAnAnalysisOfAStoppedRunIsFollowedNotSentAgain(t *testing.T) {
	b := newBench(t)
	// Photos sent alone, as an API without batches takes them.
	b.api.noBatches = true
	for i := range 12 {
		b.photo(fmt.Sprintf("IMG_%02d.jpg", i), "")
	}
	b.api.do(func(f *fakeAPI) { f.paused = true })
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		for len(b.api.madeFor()) < 8 {
			time.Sleep(time.Millisecond)
		}
		time.Sleep(20 * time.Millisecond)
		stop()
	}()

	b.measureCode = b.measure(ctx)

	b.expect(ExitAgain, "Stopped.", "8 analyses go on running on the platform, and 4 photos were not sent: run `petiole measure` again")
	if running := 0; true {
		for _, entry := range b.record().Photos {
			if entry.Running() {
				running++
			}
		}
		if running != 8 {
			t.Fatalf("%d analyses are recorded as running", running)
		}
	}

	b.api.do(func(f *fakeAPI) { f.paused = false })
	b.measureCode = b.measure(context.Background())

	b.expect(ExitOK, "4  to send", "8  still under way from an earlier run: followed, not sent again",
		"Sending    4 photos as analyses of leaf_area, and following 8 analyses of an earlier run", "Done       4 sent: 12 measured")
	for file, count := range b.api.madeFor() {
		if count != 1 {
			t.Errorf("%s was made %d analyses of", file, count)
		}
	}
}

// Without the list, as an API that has none, each analysis is asked for
// by its id.
func TestTheStatusesAreReadOneByOneWithoutTheList(t *testing.T) {
	b := newBench(t)
	// Photos sent alone, as an API without batches takes them.
	b.api.noBatches = true
	for i := range 3 {
		b.photo(fmt.Sprintf("IMG_%d.jpg", i), "")
	}
	b.api.do(func(f *fakeAPI) { f.noList = true })

	b.measureCode = b.measure(context.Background())

	b.expect(ExitOK, "Done       3 sent: 3 measured")
}

// A folder that the earlier folder runner measured goes on with
// the command, which reads its record.
func TestTheFolderRunnersRecordIsRead(t *testing.T) {
	b := newBench(t)
	b.photo("IMG_1.jpg", "")
	b.photo("IMG_2.jpg", "")
	digest, err := folder.Digest(filepath.Join(b.dir, "IMG_1.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	b.file("Petiole/sent.json", `{
 "version": 1,
 "photos": {
  "IMG_1.jpg": {"sha256": "`+digest+`", "bytes": 20, "attempt": 1, "analysis": "ana_01KB0000000000000000000000", "status": "succeeded",
   "createdAt": "2026-11-30T13:38:00Z", "code": null, "reason": null, "leaves": [{"leaf": 1, "area_cm2": 42.1}], "upload_s": 3.9, "queue_s": 11.0}
 },
 "api": "`+b.api.server.URL+`",
 "workflow": "leaf_area_v1"
}`)

	b.measureCode = b.measure(context.Background())

	b.expect(ExitOK, "1  to send", "1  measured before", "Done       1 sent: 1 measured")
	if made := b.api.madeFor(); made["IMG_1.jpg"] != 0 || made["IMG_2.jpg"] != 1 {
		t.Fatalf("analyses made: %v", made)
	}
}

func TestARecordOfAnotherAPIIsNotMixedWithThisOne(t *testing.T) {
	b := newBench(t)
	b.photo("IMG_1.jpg", "")
	b.file("Petiole/sent.json", `{"version":1,"api":"https://api.petiole.pro","workflow":"leaf_area_v1","photos":{}}`)

	b.measureCode = b.measure(context.Background())

	b.expect(ExitFailed, "records analyses of leaf_area_v1 at https://api.petiole.pro, and this run is of leaf_area_v1 at "+b.api.server.URL)
	if b.api.posts != 0 {
		t.Fatal("a photo was sent")
	}
}

func TestOnePhotoIsMeasuredOnItsOwn(t *testing.T) {
	b := newBench(t)
	b.photo("IMG_1.jpg", "")
	b.photo("IMG_2.jpg", "")

	b.measureCode = b.measure(context.Background(), filepath.Join(b.dir, "IMG_2.jpg"))

	b.expect(ExitOK, "1  to send", "Done       1 sent: 1 measured")
	if made := b.api.madeFor(); made["IMG_2.jpg"] != 1 || len(made) != 1 {
		t.Fatalf("analyses made: %v", made)
	}
	if _, ok := b.record().Photos["IMG_2.jpg"]; !ok {
		t.Fatal("the photo is not recorded in its folder")
	}
}

func TestMeasureSaysWhatIsWrongBeforeSendingAnything(t *testing.T) {
	t.Run("no such folder", func(t *testing.T) {
		b := newBench(t)
		b.measureCode = b.measure(context.Background(), filepath.Join(b.dir, "nowhere"))
		b.expect(ExitUsage, "no folder or photo at ")
	})
	t.Run("two folders", func(t *testing.T) {
		b := newBench(t)
		b.measureCode = b.measure(context.Background(), b.dir, b.dir)
		b.expect(ExitUsage, "is not expected")
	})
	t.Run("a key the API refuses", func(t *testing.T) {
		b := newBench(t)
		b.photo("IMG_1.jpg", "")
		b.api.do(func(f *fakeAPI) { f.key = "ptl_live_another" })
		b.measureCode = b.measure(context.Background(), b.dir)
		b.expect(ExitFailed, "The API did not accept the key")
	})
	t.Run("a key without the workflow", func(t *testing.T) {
		b := newBench(t)
		b.api.do(func(f *fakeAPI) { f.withoutLeafArea = true })
		b.measureCode = b.measure(context.Background(), b.dir)
		b.expect(ExitFailed, "this key may not use leaf_area; it may use calibration, image_quality.")
	})
	t.Run("flags after the folder", func(t *testing.T) {
		b := newBench(t)
		b.photo("IMG_1.jpg", "")
		b.measureCode = b.measure(context.Background(), b.dir, "--dry-run")
		b.expect(ExitOK, "Dry run    nothing was sent; a run would send 1 photo in 1 batch of leaf_area\n")
	})
}

func TestTheRecordIsJSONOfTheRunnersShape(t *testing.T) {
	b := newBench(t)
	// Photos sent alone, as an API without batches takes them.
	b.api.noBatches = true
	b.photo("IMG_1.jpg", "cancel")

	b.measureCode = b.measure(context.Background())

	data, err := os.ReadFile(filepath.Join(b.dir, "Petiole", "sent.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Version int
		API     string
		Photos  map[string]map[string]any
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	entry := record.Photos["IMG_1.jpg"]
	for _, field := range []string{"sha256", "bytes", "attempt", "analysis", "status", "code", "reason", "createdAt", "sentAt"} {
		if _, ok := entry[field]; !ok {
			t.Errorf("the entry lacks %s: %v", field, entry)
		}
	}
	if record.Version != 1 || entry["status"] != "cancelled" || entry["code"] != "no_markers" {
		t.Fatalf("record = %+v", record)
	}
}

// The ticket's done when: the folder of fixtures gives the expected
// table, and its photos with their leaves drawn, the right way up.
func TestTheFixturesGiveTheExpectedTable(t *testing.T) {
	fixtures, err := filepath.Abs(filepath.Join("testdata", "fixtures"))
	if err != nil {
		t.Fatal(err)
	}
	outcomes, err := os.ReadFile(filepath.Join("testdata", "fixtures.json"))
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(filepath.Join("testdata", "fixtures-expected.csv"))
	if err != nil {
		t.Fatal(err)
	}
	b := newBench(t)
	if err := os.CopyFS(b.dir, os.DirFS(fixtures)); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(outcomes, &b.api.outcomes); err != nil {
		t.Fatal(err)
	}

	b.measureCode = b.measure(context.Background())

	b.expect(ExitOK,
		"                       leaves  area cm²\n", "plot 1/IMG_0001.jpg       2      60.0\n",
		"plot 2/IMG_0004.jpg  not measured: The photo does not show the calibration pad (no_markers)",
		"plot 2/IMG_0005.jpg  no leaf was found\n",
		"Done       5 sent: 4 measured, 1 not measured",
		"Marked     "+filepath.Join("Petiole", "marked")+": the photos, their leaves drawn\n",
	)
	if last := "Table      " + filepath.Join("Petiole", "results.csv") + "\n           3 photos measured, 4 leaves\n           3 not measured: 1 image_type_not_allowed, 1 no_leaf, 1 no_markers\n"; !strings.HasSuffix(b.stdout.String(), last) {
		t.Errorf("the last lines are not\n%s", last)
	}
	if got := b.table(); got != string(expected) {
		t.Errorf("the table is\n%s\nnot\n%s", got, expected)
	}

	for rel, size := range map[string]image.Point{
		"plot 1/IMG_0001.jpg":     {400, 300},
		"plot 1/IMG_0002.jpg":     {300, 400},
		"plot 2/IMG_0003.png.jpg": {320, 240},
	} {
		marked := b.marked(rel)
		if marked.Bounds().Size() != size {
			t.Errorf("marked/%s is %v, not %v", rel, marked.Bounds().Size(), size)
		}
	}
	// The photo stored on its side is drawn on as it is shown: its leaf's
	// left edge, at 0.2 of 300 pixels, is magenta; its lower half is not.
	upright := b.marked("plot 1/IMG_0002.jpg")
	if !magenta(upright.At(60, 120)) || magenta(upright.At(150, 330)) {
		t.Errorf("the outline is not where the leaf is: %v at its edge, %v below it", upright.At(60, 120), upright.At(150, 330))
	}
	if _, err := os.Stat(filepath.Join(b.dir, "Petiole", "marked", "plot 2", "IMG_0005.jpg")); err == nil {
		t.Error("a photo with no leaf was drawn")
	}

	// Again: nothing is sent or read, and the table is the same.
	results := b.api.results
	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "Sending    nothing: no photo is new\n")
	if b.api.results != results || b.table() != string(expected) {
		t.Fatalf("a second run read %d results, and wrote\n%s", b.api.results-results, b.table())
	}

	// A marked photo deleted is drawn again from its result.
	os.Remove(filepath.Join(b.dir, "Petiole", "marked", "plot 1", "IMG_0002.jpg"))
	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "Reading    the results of 1 photo measured before\n", "  plot 1/IMG_0002.jpg       1      72.0\n")
	b.marked("plot 1/IMG_0002.jpg")
}

// table is the folder's table, each analysis that is the record's for
// its file written ANALYSIS.
func (b *bench) table() string {
	b.t.Helper()
	data, err := os.ReadFile(filepath.Join(b.dir, "Petiole", "results.csv"))
	if err != nil {
		b.t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		b.t.Fatal(err)
	}
	record := b.record()
	for _, row := range rows[1:] {
		if row[8] == "" {
			continue
		}
		if entry := record.Photos[row[0]]; entry == nil || entry.Analysis != row[8] {
			b.t.Errorf("%s is given analysis %s, and the record has %+v", row[0], row[8], entry)
		}
		row[8] = "ANALYSIS"
	}
	var out bytes.Buffer
	writer := csv.NewWriter(&out)
	writer.WriteAll(rows)

	return out.String()
}

func (b *bench) marked(rel string) image.Image {
	b.t.Helper()
	file, err := os.Open(filepath.Join(b.dir, "Petiole", "marked", filepath.FromSlash(rel)))
	if err != nil {
		b.t.Fatal(err)
	}
	defer file.Close()
	marked, err := jpeg.Decode(file)
	if err != nil {
		b.t.Fatal(err)
	}

	return marked
}

func magenta(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r>>8 > 200 && g>>8 < 110 && b>>8 > 110
}

// A result that cannot be read now is read by the next run; the photo is
// not sent again.
func TestAResultThatCannotBeReadIsReadByTheNextRun(t *testing.T) {
	b := newBench(t)
	b.photo("IMG_1.jpg", "")
	b.api.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/result") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		b.api.serve(w, r)
	})

	b.measureCode = b.measure(context.Background())

	b.expect(ExitAgain, "IMG_1.jpg  measured; the result could not be read: 500", "The next run reads the 1 result not read now.",
		"results.csv\n           0 photos measured, 0 leaves\n           1 not measured: 1 result_not_read\n")

	b.api.server.Config.Handler = http.HandlerFunc(b.api.serve)
	posts := b.api.posts
	b.measureCode = b.measure(context.Background())

	b.expect(ExitOK, "Reading    the results of 1 photo measured before\n", "  IMG_1.jpg       1      10.0  its leaves could not be drawn: ", "results.csv\n           1 photo measured, 1 leaf\n")
	if b.api.posts != posts {
		t.Fatal("the photo was sent again")
	}
}
