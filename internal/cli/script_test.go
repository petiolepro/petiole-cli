package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/run"
)

// jsonLines are a run's lines on stdout, each read as JSON; a line that
// is not fails the test.
func jsonLines(t *testing.T, stdout string) []map[string]any {
	t.Helper()
	var all []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(stdout))
	for scanner.Scan() {
		var line map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("stdout has a line that is no JSON: %q", scanner.Text())
		}
		all = append(all, line)
	}

	return all
}

// conforms checks a line against the reference: its schema, an event it
// lists, every field one of that event's with its type, and every field
// that is not optional there.
func conforms(t *testing.T, ref LinesReference, line map[string]any) {
	t.Helper()
	if line["schema"] != float64(ref.Schema) {
		t.Errorf("a line's schema is %v: %v", line["schema"], line)
	}
	index := slices.IndexFunc(ref.Events, func(e LineRef) bool { return e.Event == line["event"] })
	if index < 0 {
		t.Errorf("the event %v is not the reference's: %v", line["event"], line)
		return
	}
	fields := ref.Events[index].Fields
	for name, value := range line {
		at := slices.IndexFunc(fields, func(f FieldRef) bool { return f.Name == name })
		if at < 0 {
			t.Errorf("%v has a field %s the reference has not", line["event"], name)
			continue
		}
		if got, want := typeOf(value), fields[at].Type; got != want && !(want == "number" && got == "integer") {
			t.Errorf("%v.%s is %s, and the reference says %s", line["event"], name, got, want)
		}
	}
	for _, field := range fields {
		if _, ok := line[field.Name]; !ok && !field.Optional {
			t.Errorf("%v has no %s, which the reference says it always has: %v", line["event"], field.Name, line)
		}
	}
}

func typeOf(value any) string {
	switch v := value.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64:
		if v == math.Trunc(v) {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}

	return fmt.Sprintf("%T", value)
}

// The ticket's "done when", its second half: --json's lines are held to
// the schema the reference publishes, every event of it, as a run writes
// them and as each kind of event is written.
func TestTheJSONLinesAreTheReferences(t *testing.T) {
	ref := reference(t).Lines
	if ref.Schema != LinesSchema || ref.Command != "petiole measure --json" || len(ref.Events) != len(Lines) {
		t.Fatalf("the reference's lines: %d %q, %d events", ref.Schema, ref.Command, len(ref.Events))
	}
	for _, event := range ref.Events {
		if event.About == "" || len(event.Fields) < 3 || event.Fields[0].Name != "schema" || event.Fields[1].Name != "event" {
			t.Errorf("event %s: %+v", event.Event, event)
		}
	}

	// Each kind of event, as the writer writes it.
	var written bytes.Buffer
	l := newLines(&written)
	two, zero := []folder.Leaf{{Leaf: 1, AreaCM2: cm2(12)}, {Leaf: 2, AreaCM2: cm2(48)}}, []folder.Leaf{}
	objects := []folder.Object{{Type: "photo", Properties: map[string]json.RawMessage{"verdict": json.RawMessage(`"retake"`), "reasons": json.RawMessage(`["blurred"]`)}}}
	batch := folder.BatchRecord{Status: "running", Items: 3, Counts: folder.BatchCounts{Pending: 2, Succeeded: 1}}
	for _, event := range []run.Event{
		{Kind: run.Sent, Rel: "a.jpg", Entry: folder.Entry{Analysis: "ana_1"}},
		{Kind: run.Sent, Rel: "b.jpg", Entry: folder.Entry{Batch: "bat_1", Status: folder.StatusUploaded}},
		{Kind: run.Measured, Rel: "a.jpg", Entry: folder.Entry{Analysis: "ana_1", Leaves: &two}},
		{Kind: run.Measured, Rel: "b.jpg", Entry: folder.Entry{Analysis: "ana_2", Leaves: &zero}},
		{Kind: run.Measured, Rel: "c.jpg", Entry: folder.Entry{Analysis: "ana_3", Objects: &objects}},
		{Kind: run.Measured, Rel: "d.jpg", Entry: folder.Entry{Analysis: "ana_4"}, Reason: "the result could not be read: 500"},
		{Kind: run.Ended, Rel: "e.jpg", Entry: folder.Entry{Analysis: "ana_5", Status: folder.StatusCancelled, Code: "no_markers", Reason: "No ArUco markers found."}},
		{Kind: run.Ended, Rel: "f.jpg", Entry: folder.Entry{Analysis: "ana_6", Status: folder.StatusFailed, Code: "model_unavailable"}},
		{Kind: run.Ended, Rel: "g.jpg", Entry: folder.Entry{Batch: "bat_1", Status: folder.StatusSkipped, Code: folder.CodeBatchStopped}},
		{Kind: run.Ended, Rel: "h.jpg", Entry: folder.Entry{Status: folder.StatusSucceeded}},
		{Kind: run.Refused, Rel: "i.jpg", Entry: folder.Entry{Status: folder.StatusRefused, Code: "image_type_not_allowed", Reason: "HEIC"}},
		{Kind: run.NotSent, Rel: "j.jpg", Code: folder.CodeUnreadable, Reason: "could not be read: permission denied"},
		{Kind: run.NotSent, Rel: "k.jpg", Code: folder.CodeNotSent, Reason: "could not be sent: 503", Again: true},
		{Kind: run.Sending, Rel: "l.jpg"},
		{Kind: run.Changed, Rel: "l.jpg", Step: "step 1 of 3"},
		{Kind: run.BatchMade, Batch: "bat_1", BatchRecord: batch},
		{Kind: run.BatchStarted, Batch: "bat_1", BatchRecord: batch},
		{Kind: run.BatchCancelling, Batch: "bat_1", BatchRecord: batch},
		{Kind: run.BatchEnded, Batch: "bat_1", BatchRecord: folder.BatchRecord{Status: "ended", Items: 3, Code: "no_markers", Reason: "The photos do not show the pad."}},
	} {
		l.event(event)
	}
	lines := jsonLines(t, written.String())
	var events []string
	for _, line := range lines {
		conforms(t, ref, line)
		events = append(events, line["event"].(string))
	}
	if want := []string{"sent", "sent", "measured", "measured", "measured", "measured", "not_measured", "failed", "not_run", "refused", "not_sent", "not_sent",
		"batch_made", "batch_started", "batch_cancelling", "batch_ended"}; !slices.Equal(events, want) {
		t.Errorf("the events written are %v, not %v", events, want)
	}
	if lines[2]["leaves"] != 2.0 || lines[2]["areaCm2"] != 60.0 || lines[3]["leaves"] != 0.0 || lines[8]["again"] != false || lines[11]["again"] != true {
		t.Errorf("the lines say %v", lines)
	}
	if verdicts := lines[4]["verdicts"].([]any); len(verdicts) != 1 || verdicts[0].(map[string]any)["verdict"] != "retake" {
		t.Errorf("the objects' line is %v", lines[4])
	}

	// As runs write them, each to its done line, whose exit is the run's;
	// and the words on stderr alone.
	seen := map[string]bool{}
	for _, c := range []struct {
		name string
		set  func(*bench)
		args []string
	}{
		{"the fixtures, in a batch", func(b *bench) {}, nil},
		{"image_quality_v1", func(b *bench) {}, []string{"--workflow", imageQuality}},
		{"photos alone, one refused, one failed, the day's quota used up", func(b *bench) {
			b.api.do(func(f *fakeAPI) { f.noBatches, f.quota = true, 4 })
			b.photo("refuse.jpg", "refuse")
			b.photo("fail.jpg", "fail")
		}, nil},
		{"a dry run", func(b *bench) {}, []string{"--dry-run"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := fixtureBench(t)
			c.set(b)
			code := b.measure(context.Background(), append([]string{"--json"}, c.args...)...)
			lines := jsonLines(t, b.stdout.String())
			if len(lines) < 2 || lines[0]["event"] != "check" || lines[len(lines)-1]["event"] != "done" || lines[len(lines)-1]["exit"] != float64(code) {
				t.Fatalf("exit %d, lines %v\n%s", code, lines, b.stderr.String())
			}
			for _, line := range lines {
				conforms(t, ref, line)
				seen[line["event"].(string)] = true
			}
			if !strings.Contains(b.stderr.String(), "Folder     ") {
				t.Errorf("the words are not on stderr:\n%s", b.stderr.String())
			}
		})
	}
	for _, event := range []string{"check", "sent", "measured", "not_measured", "failed", "refused", "batch_made", "batch_started", "batch_ended", "done"} {
		if !seen[event] {
			t.Errorf("no run wrote a %s line", event)
		}
	}
}

// The ticket's "done when", its first half: a script loops on 3 until 0
// over a folder larger than the day's limit, the fake API's day turned
// between runs; whether the limit is the API's quota or --daily-limit.
func TestAScriptLoopsOnThreeUntilZero(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*fakeAPI)
		args []string
	}{
		{"the API's quota", func(f *fakeAPI) { f.quota = 5 }, nil},
		{"--daily-limit", func(f *fakeAPI) {}, []string{"--daily-limit", "5"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t)
			b.photos(12, "")
			b.api.do(func(f *fakeAPI) { f.noBatches = true; c.set(f) })

			var codes []int
			for len(codes) < 10 {
				code := b.measure(context.Background(), append([]string{"--json"}, c.args...)...)
				lines := jsonLines(t, b.stdout.String())
				if done := lines[len(lines)-1]; done["event"] != "done" || done["exit"] != float64(code) {
					t.Fatalf("the last line is %v, and the exit %d", done, code)
				}
				codes = append(codes, code)
				if code != ExitAgain {
					break
				}
				// The day turns: the organisation's analyses start again.
				b.api.do(func(f *fakeAPI) { f.used = 0 })
			}

			if !slices.Equal(codes, []int{ExitAgain, ExitAgain, ExitOK}) {
				t.Fatalf("the exits were %v:\n%s", codes, b.output())
			}
			if made := b.api.madeFor(); len(made) != 12 {
				t.Fatalf("%d photos were measured", len(made))
			}
			for file, n := range b.api.madeFor() {
				if n != 1 {
					t.Errorf("%s was made %d analyses of", file, n)
				}
			}
			b.measureCode = ExitOK
			b.expect(ExitOK, "results.csv\n           12 photos measured, 12 leaves\n")
		})
	}
}

// --detach leaves once the batch has started, exit 0; the next run
// follows it and reads the results.
func TestDetachLeavesOnceTheBatchHasStarted(t *testing.T) {
	b := newBench(t)
	b.photos(10, "")

	b.measureCode = b.measure(context.Background(), "--detach", "--json")

	b.expect(ExitOK, "Batch      bat_00000000000000000000000001  started\n", "Detached   10 sent: ", "10 analyses go on running on the platform")
	done := jsonLines(t, b.stdout.String())
	if last := done[len(done)-1]; last["exit"] != 0.0 || last["running"] != 10.0 || last["measured"] != 0.0 {
		t.Fatalf("the done line is %v", last)
	}
	if b.api.results != 0 || b.api.batchStatuses()[0] != "running" {
		t.Fatalf("%d results read, the batch %v", b.api.results, b.api.batchStatuses())
	}

	b.api.finishBatches()
	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "Following  1 batch of an earlier run", "results.csv\n           10 photos measured, 10 leaves\n")
	if len(b.api.batches) != 1 {
		t.Errorf("%d batches were made", len(b.api.batches))
	}
}

// 1 outranks 3: a run that leaves photos to send again and one a person
// should look at says the person.
func TestAPersonToLookOutranksARunToGoOn(t *testing.T) {
	for _, c := range []struct{ a, b, want int }{
		{ExitOK, ExitAgain, ExitAgain}, {ExitAgain, ExitFailed, ExitFailed}, {ExitFailed, ExitAgain, ExitFailed}, {ExitAgain, ExitOK, ExitAgain}, {ExitOK, ExitOK, ExitOK},
	} {
		if got := worse(c.a, c.b); got != c.want {
			t.Errorf("worse(%d, %d) = %d", c.a, c.b, got)
		}
	}
	if exitOf(run.Result{}, counts{failed: 1, forGood: 1}, false) != ExitFailed || exitOf(run.Result{}, counts{failed: 1}, false) != ExitAgain ||
		exitOf(run.Result{Running: []string{"a"}}, counts{}, true) != ExitOK || exitOf(run.Result{Running: []string{"a"}}, counts{}, false) != ExitAgain {
		t.Error("exitOf does not rank its reasons")
	}
}

func cm2(v float64) *float64 { return &v }
