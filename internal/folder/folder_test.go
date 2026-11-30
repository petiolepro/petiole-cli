package folder

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

var takes = Takes{Workflow: "leaf_area_v1", Types: []string{"image/jpeg", "image/png"}, MaxBytes: 100}

func write(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Sniff tells JPEG, PNG and HEIC as the API does (profiles.sniff of
// petiole-api), so the check and the API agree.
func TestSniffTellsTypesAsTheAPIDoes(t *testing.T) {
	for head, want := range map[string]string{
		"\xff\xd8\xff\xe0\x00\x10JFIF":        "image/jpeg",
		"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR": "image/png",
		"\x00\x00\x00\x18ftypheic\x00\x00":    "image/heic",
		"\x00\x00\x00\x18ftypmif1\x00\x00":    "image/heic",
		"\x00\x00\x00\x1cftypavif\x00\x00":    "image/avif",
		"II*\x00\x08\x00\x00\x00":             "image/tiff",
		"RIFF\x00\x00\x00\x00WEBPVP8 ":        "image/webp",
		"GIF89a\x01\x00":                      "image/gif",
		"\xff\xd8":                            "",
		"%PDF-1.7":                            "",
		"":                                    "",
	} {
		if got := Sniff([]byte(head)); got != want {
			t.Errorf("Sniff(%q) = %q, want %q", head, got, want)
		}
	}
}

func TestSizeIsSaidAsTheLimitsAre(t *testing.T) {
	for n, want := range map[int64]string{20 << 20: "20 MB", 25480396: "24.3 MB", 2048: "2 KB", 12: "12 bytes"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestScanWalksTheFolderAndWhatIsInsideIt(t *testing.T) {
	root := t.TempDir()
	write(t, root, "b.jpg", "\xff\xd8\xffb")
	write(t, root, "plot 1/a.PNG", "\x89PNG\r\n\x1a\na")
	write(t, root, "plot 1/deep/c.jpeg", "\xff\xd8\xffc")
	write(t, root, "plot 1/readme.md", "notes")
	write(t, root, ".git/x.jpg", "\xff\xd8\xffx")
	write(t, root, "petiole/marked/b.jpg", "\xff\xd8\xffb")
	write(t, root, "big.jpg", "\xff\xd8\xff"+string(make([]byte, 200)))

	check, err := Scan(root, takes)
	if err != nil {
		t.Fatal(err)
	}

	var rels []string
	for _, photo := range check.Photos {
		rels = append(rels, photo.Rel)
	}
	if !slices.Equal(rels, []string{"b.jpg", "plot 1/a.PNG", "plot 1/deep/c.jpeg"}) {
		t.Fatalf("photos = %v", rels)
	}
	if check.Photos[1].Type != "image/png" || check.Photos[0].Size != 4 {
		t.Fatalf("photo = %+v", check.Photos[1])
	}
	if len(check.Left) != 1 || check.Left[0].Rel != "big.jpg" || check.Others != 1 {
		t.Fatalf("left %+v, others %d", check.Left, check.Others)
	}
}

func TestScanFollowsALinkToAFileButNotToAFolder(t *testing.T) {
	root := t.TempDir()
	elsewhere := t.TempDir()
	target := write(t, elsewhere, "photo.jpg", "\xff\xd8\xffp")
	if err := os.Symlink(target, filepath.Join(root, "linked.jpg")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if err := os.Symlink(root, filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}

	check, err := Scan(root, takes)

	if err != nil || len(check.Photos) != 1 || check.Photos[0].Rel != "linked.jpg" {
		t.Fatalf("check = %+v, %v", check, err)
	}
}

func TestAPhotoGivenAloneIsCheckedInItsFolder(t *testing.T) {
	root := t.TempDir()
	path := write(t, root, "a.jpg", "\xff\xd8\xffa")
	write(t, root, "b.jpg", "\xff\xd8\xffb")

	check, err := Scan(path, takes)

	if err != nil || check.Root != root || len(check.Photos) != 1 || check.Photos[0].Rel != "a.jpg" {
		t.Fatalf("check = %+v, %v", check, err)
	}
}

func TestTheRecordIsKeptWholeBesideThePhotos(t *testing.T) {
	root := t.TempDir()
	record, err := LoadRecord(root)
	if err != nil || len(record.Photos) != 0 {
		t.Fatalf("a folder with no record: %+v, %v", record, err)
	}
	record.API = "https://api.petiole.pro"
	record.Photos["a.jpg"] = &Entry{SHA256: "abc", Attempt: 1, Analysis: "ana_1", Status: "queued"}

	if err := record.Save(); err != nil {
		t.Fatal(err)
	}
	again, err := LoadRecord(root)
	if err != nil || again.API != record.API || again.Photos["a.jpg"].Analysis != "ana_1" || !again.Photos["a.jpg"].Running() {
		t.Fatalf("read back: %+v, %v", again, err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, Out))
	if len(entries) != 1 {
		t.Fatalf("%s holds %d files: the temporary one was left", Out, len(entries))
	}

	write(t, root, "Petiole/sent.json", `{"version":2,"photos":{}}`)
	if _, err := LoadRecord(root); err == nil {
		t.Fatal("a record of another version was read")
	}
}

func TestThePlanSendsTheNewTheChangedAndTheFailed(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"new", "measured", "no-pad", "refused", "failed", "running", "changed", "half-sent"} {
		write(t, root, name+".jpg", "\xff\xd8\xff"+name)
	}
	check, err := Scan(root, takes)
	if err != nil {
		t.Fatal(err)
	}
	digest := func(name string) string {
		sum, err := Digest(filepath.Join(root, name+".jpg"))
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	record, _ := LoadRecord(root)
	record.Photos = map[string]*Entry{
		"measured.jpg":  {SHA256: digest("measured"), Attempt: 1, Analysis: "ana_1", Status: StatusSucceeded},
		"no-pad.jpg":    {SHA256: digest("no-pad"), Attempt: 1, Analysis: "ana_2", Status: StatusCancelled},
		"refused.jpg":   {SHA256: digest("refused"), Attempt: 1, Status: StatusRefused},
		"failed.jpg":    {SHA256: digest("failed"), Attempt: 2, Analysis: "ana_3", Status: StatusFailed},
		"running.jpg":   {SHA256: digest("running"), Attempt: 1, Analysis: "ana_4", Status: "running"},
		"changed.jpg":   {SHA256: "what it was", Attempt: 1, Analysis: "ana_5", Status: StatusSucceeded},
		"half-sent.jpg": {SHA256: digest("half-sent"), Attempt: 1},
	}

	plan := record.Plan(check, false)

	sends := map[string]Send{}
	for _, send := range plan.Send {
		sends[send.Rel] = send
	}
	if len(sends) != 4 || sends["new.jpg"].Attempt != 1 || sends["new.jpg"].Again ||
		sends["failed.jpg"].Attempt != 3 || !sends["failed.jpg"].Again ||
		sends["changed.jpg"].Attempt != 2 || sends["changed.jpg"].SHA256 != digest("changed") ||
		sends["half-sent.jpg"].Attempt != 2 {
		t.Fatalf("sends = %+v", sends)
	}
	if plan.Measured != 1 || plan.NotMeasured != 2 || len(plan.Follow) != 1 || plan.Follow[0] != (Follow{Rel: "running.jpg", Analysis: "ana_4"}) {
		t.Fatalf("plan = %+v", plan)
	}
}

// A photo whose size and time are those recorded is not read again: a
// folder of thousands is told apart from its record at once.
func TestThePlanTrustsTheRecordedDigestOfAnUnchangedFile(t *testing.T) {
	root := t.TempDir()
	path := write(t, root, "a.jpg", "\xff\xd8\xffa")
	when := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	check, _ := Scan(root, takes)
	record, _ := LoadRecord(root)
	record.Photos["a.jpg"] = &Entry{SHA256: "recorded", Bytes: 4, ModTime: when.Format(time.RFC3339Nano), Attempt: 1, Status: StatusSucceeded}

	if plan := record.Plan(check, false); plan.Measured != 1 || len(plan.Send) != 0 {
		t.Fatalf("an unchanged file was read again: %+v", plan)
	}

	later := when.Add(time.Minute)
	os.Chtimes(path, later, later)
	check, _ = Scan(root, takes)
	if plan := record.Plan(check, false); len(plan.Send) != 1 || !plan.Send[0].Again {
		t.Fatalf("a file touched since was not read again: %+v", plan)
	}
}
