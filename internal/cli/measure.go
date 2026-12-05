package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/run"
)

const (
	// Workflow is the workflow petiole measure runs a photo through
	// unless --workflow names another, by its name: the leaf area,
	// folder.LeafArea. A session holds the workflow it measures with, as
	// the API gave it, so nothing below prepare names this one.
	Workflow = "leaf_area"
	// DefaultDailyLimit is an organisation's analyses a day on the
	// platform unless it was raised, and DefaultBatchDailyLimit the
	// photos its batches may start a day, which are not among them. A key
	// can read neither of its organisation's.
	DefaultDailyLimit      = 500
	DefaultBatchDailyLimit = 5000
	// perMinute is the requests a minute a run keeps to, of the 60 an
	// organisation's keys and users share.
	perMinute = 50
)

// measureOptions are petiole measure's flags.
type measureOptions struct {
	dryRun, plain, again bool
	asJSON, detach       bool
	checked              bool
	limit, dailyLimit    int
	workflow             string
}

// measure checks a folder's photos against what the workflow takes, then
// sends each as an analysis and follows it to its end, writing the table
// and the marked photos beside them. In a terminal it is the live view;
// with --plain, or when the output is no terminal, a line a photo. With
// --json, stdout is a JSON line an event, and the words go to stderr.
// With --detach, it leaves once the photos are sent and their batches
// started.
func measure(ctx context.Context, env Env, o measureOptions, paths []string) int {
	if o.limit < 0 || o.dailyLimit < 0 {
		fmt.Fprintln(env.Stderr, "petiole measure: --limit and --daily-limit are counts of photos.")
		return ExitUsage
	}
	path := "."
	if len(paths) == 1 {
		path = paths[0]
	}

	var out *lines
	if o.asJSON {
		out = newLines(env.Stdout)
		env.Stdout = env.Stderr
	}
	s, code := prepare(ctx, env, prepareOptions{name: "petiole measure", path: path, workflow: o.workflow, limit: o.limit, dailyLimit: o.dailyLimit, again: o.again, checked: o.checked})
	if s == nil {
		return code
	}
	s.lines, s.options.Detach = out, o.detach
	if env.Screen != nil && !o.plain && !o.asJSON && !o.detach && !o.dryRun && s.hasFiles() {
		return live(ctx, env, s, false)
	}
	s.printCheck()
	s.lines.check(s)
	if o.dryRun {
		would := "nothing to send"
		if first, rest, _ := strings.Cut(s.startWords(), " "); first == "Sending" {
			would = "a run would send " + rest
		} else if first == "Following" {
			would = "a run would follow " + rest
		}
		row(env.Stdout, "Dry run", "nothing was sent; "+would)
		s.lines.done(s, run.Result{}, counts{}, folder.Summary{}, ExitOK)
		return ExitOK
	}
	if !s.hasFiles() {
		fmt.Fprintf(env.Stdout, "No photo here to send to %s.\n", folder.Name(s.workflow.ID))
		s.lines.done(s, run.Result{}, counts{}, folder.Summary{}, ExitFailed)
		return ExitFailed
	}

	return s.plainRun(ctx)
}

// nothingNew is said in place of what a run sends, when every photo was
// sent before.
const nothingNew = "nothing: no photo is new"

// plainRun runs the session a line a photo.
func (s *session) plainRun(ctx context.Context) int {
	env := s.env
	code := s.code()
	var result run.Result
	t := newTally(s.registry, s.mode)
	if s.work() == 0 {
		row(env.Stdout, "Sending", nothingNew)
	} else {
		if err := s.start(); err != nil {
			fmt.Fprintln(env.Stderr, "petiole measure:", err)
			return ExitFailed
		}
		s.printStart()
		photos := s.photoRows()
		result = s.execute(ctx, func(event run.Event) {
			s.lines.event(event)
			if words := batchLine(event); words != "" {
				row(env.Stdout, "Batch", words)
			}
			if words := t.take(event); words != "" {
				photos.write(event.Rel, words, t.figures)
			}
		})
		fmt.Fprintln(env.Stdout)
		code = worse(code, summarise(env, s.base, s.record, result, t.counts, s.options.Detach, s.words()))
	}

	summary, err := s.finish(result)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %v\n", s.words().command, err)
		code = ExitFailed
	} else {
		code = worse(code, s.printEnd(summary))
	}
	s.lines.done(s, result, t.counts, summary, code)

	return code
}

// session is a folder made ready to measure: the key's client, the check,
// the record, and the plan, cut to the day's analyses and to --limit.
type session struct {
	env  Env
	base string
	// workflow is what the photos are run through, as the API gave it.
	workflow api.Workflow
	// lines writes the run as JSON lines, with --json; nil without.
	lines *lines
	// registry is the API's object types, and columns the table's of
	// them, for any workflow but the leaf area, whose table is its own.
	registry api.Registry
	columns  []string
	// mode makes the session petiole check's or petiole correct's; nil
	// for a measurement. checking is the check's.
	mode     mode
	checking *checking
	// unchecked are the photos --checked does not send, and why.
	unchecked []folder.Left
	// batches says the API takes batches, and the run sends them.
	batches    bool
	limitGiven bool
	client     *api.Client
	options    run.Options
	takes      folder.Takes
	check      folder.Check
	record     *folder.Record
	plan       folder.Plan
	notSent    []folder.Left
	held       []folder.Left
	toSend     int
	byLimit    int
	byDay      int
	used       int
	usageErr   error
	dailyLimit int
	today      time.Time
}

// prepareOptions say what prepare makes ready: under the command's name,
// the folder or photo, the workflow, and the run's limits; with checked,
// only the photos whose check said ready; with checking, a check, and
// with mode, another command's run of the workflow.
type prepareOptions struct {
	name, path, workflow string
	limit, dailyLimit    int
	again, checked       bool
	checking             *checking
	mode                 mode
}

// A mode is what a command makes of measure's session: how a photo's
// line, the table, the last lines and the first are said.
type mode interface {
	// head says what the run is, in the lines under the folder's: a
	// label and its words each.
	head(s *session) [][2]string
	// line says a photo's result, and whether it is as hoped.
	line(objects []folder.Object) (string, bool)
	// finish writes the table, and what else the run writes.
	finish(s *session, why []folder.Left) (folder.Summary, error)
	// printEnd says the last lines, and returns the exit code they call
	// for; doneWords says them in the live view's last line.
	printEnd(s *session, summary folder.Summary) int
	doneWords(s *session, summary folder.Summary) string
	commandWords() runWords
	title(s *session) string
	// ends name the two ends of a photo in the live view, as its line
	// was as hoped or not: a check's are "ready" and "not ready".
	ends() (good, bad string)
}

// prepare does all that comes before the first photo is sent, of the
// workflow given. What stops it is said on stderr, under name, and the
// session is then nil.
func prepare(ctx context.Context, env Env, o prepareOptions) (*session, int) {
	name, path, workflow, limit, dailyLimit, again := o.name, o.path, o.workflow, o.limit, o.dailyLimit, o.again
	info, err := os.Stat(path)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: no folder or photo at %s.\n", name, path)
		return nil, ExitUsage
	}
	client, base, code := signedIn(env, name)
	if client == nil {
		return nil, code
	}
	s := newSession(env, client, base, workflow)
	s.dailyLimit, s.checking, s.mode = dailyLimit, o.checking, o.mode
	if o.checking != nil {
		s.mode = o.checking
	}
	workflows, err := keyWorkflows(ctx, env, s.client, base)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %s\n", name, explain(err, base))
		return nil, ExitFailed
	}
	if s.mode != nil && !slices.ContainsFunc(workflows, func(w api.Workflow) bool { return folder.Calls(workflow, w.ID) }) {
		fmt.Fprintf(env.Stderr, "%s: this key may not use %s. %s\n", name, workflow, openKeyWords)
		return nil, ExitFailed
	}
	if !s.choose(ctx, name, workflows, workflow) {
		return nil, ExitFailed
	}
	if s.checking != nil {
		if ok, code := s.checking.chooseTarget(ctx, s, name, workflows); !ok {
			return nil, code
		}
	}

	// An API with batches sends the photos in them: they run together,
	// and outside the day's analyses and the cap on those running. Only
	// an API that has no batches at all sends each photo alone: one that
	// could not say for a moment is not taken for one, since photos sent
	// alone count against the day's analyses.
	switch _, err := s.client.Batches(ctx); {
	case err == nil:
		s.batches = true
		s.options.Batches = true
	case api.Absent(err):
	default:
		fmt.Fprintf(env.Stderr, "%s: %s\n", name, explain(err, base))
		return nil, ExitFailed
	}
	s.limitGiven = dailyLimit > 0
	switch {
	case s.limitGiven:
	case s.batches:
		s.dailyLimit = DefaultBatchDailyLimit
	default:
		s.dailyLimit = DefaultDailyLimit
	}

	where, _ := filepath.Abs(path)
	row(env.Stdout, map[bool]string{true: "Folder", false: "Photo"}[info.IsDir()], where)
	head := [][2]string{{"Workflow", takesWords(folder.Name(s.workflow.ID), s.takes.Types, s.takes.MaxBytes)}}
	if s.mode != nil {
		head = s.mode.head(s)
	}
	for _, line := range head {
		row(env.Stdout, line[0], line[1])
	}
	if s.check, err = folder.Scan(path, s.takes); err != nil {
		fmt.Fprintf(env.Stderr, "%s: the folder could not be read: %v\n", name, err)
		return nil, ExitFailed
	}
	if s.checking != nil {
		s.checking.takeSample(&s.check)
	}
	if s.record, err = folder.LoadRecord(s.check.Root, s.workflow.ID); err != nil {
		fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return nil, ExitFailed
	}
	if (s.record.API != "" && s.record.API != base) || (s.record.Workflow != "" && s.record.Workflow != s.workflow.ID) {
		fmt.Fprintf(env.Stderr, "%s: %s records analyses of %s at %s, and this run is of %s at %s. Move it away to start afresh.\n",
			name, s.record.Path(), s.record.Workflow, s.record.API, s.workflow.ID, base)
		return nil, ExitFailed
	}
	s.plan = s.record.Plan(s.check, again, s.workflow.AlgorithmVersion)
	if ctx.Err() != nil {
		fmt.Fprintln(env.Stdout, "Stopped before anything was sent.")
		return nil, ExitFailed
	}
	if o.checked && !s.keepChecked(ctx, name, workflows) {
		return nil, ExitFailed
	}

	// The day's analyses, as far as the key can see them: its own.
	s.today = time.Now().UTC()
	s.used, s.usageErr = usedOn(ctx, s.client, s.today)
	left := max(s.dailyLimit-s.used, 0)
	toSend := s.plan.Send
	s.toSend = len(toSend)
	if limit > 0 && len(toSend) > limit {
		s.byLimit = len(toSend) - limit
		for _, send := range toSend[limit:] {
			s.held = append(s.held, folder.Left{Rel: send.Rel, Code: folder.CodeNotSent, Reason: "waits for the next run, as --limit said"})
		}
		toSend = toSend[:limit]
	}
	if len(toSend) > left {
		s.byDay = len(toSend) - left
		for _, send := range toSend[left:] {
			s.held = append(s.held, folder.Left{Rel: send.Rel, Code: codeDailyLimit, Reason: "waits for the next day's analyses, after midnight UTC"})
		}
		toSend = toSend[:left]
	}
	s.plan.Send = toSend
	s.notSent = append(append(append([]folder.Left{}, s.check.Left...), s.plan.Unread...), s.unchecked...)

	return s, ExitOK
}

// takesWords say a workflow and what it takes: "leaf_area, which takes
// JPEG and PNG up to 20 MB".
func takesWords(name string, types []string, maxBytes int64) string {
	return fmt.Sprintf("%s, which takes %s up to %s", name, folder.TypeNames(types), folder.Size(maxBytes))
}

// newSession is a session of the client, its requests paced to the
// API's limit, and its run's options, of the workflow.
func newSession(env Env, client *api.Client, base, workflow string) *session {
	s := &session{env: env, base: base, client: client, options: run.Defaults(workflow)}
	if env.Run != nil {
		s.options = env.Run(workflow)
	} else {
		s.client.Pace = &api.Pacer{Every: time.Minute / perMinute, Burst: 10}
	}

	return s
}

// choose takes the workflow word calls among those the key may use, by
// its name or its id, and, for any but the leaf area, the registry its
// table's columns are written from. What stops it is said on stderr,
// under name.
func (s *session) choose(ctx context.Context, name string, workflows []api.Workflow, word string) bool {
	var found bool
	if s.workflow, found = usable(s.env, name, workflows, word); !found {
		return false
	}
	s.options.Workflow, s.options.Version = s.workflow.ID, s.workflow.AlgorithmVersion
	if !folder.ValidWorkflow(s.workflow.ID) {
		fmt.Fprintf(s.env.Stderr, "%s: the API names a workflow %q, which cannot name a folder of results.\n", name, s.workflow.ID)
		return false
	}
	s.takes = folder.Takes{Workflow: folder.Name(s.workflow.ID), Types: s.workflow.Inputs.MimeTypes, MaxBytes: s.workflow.Inputs.MaxSizeBytes}
	// Any other workflow's table is written from the registry: its
	// columns are its object types' properties.
	if s.workflow.ID != folder.LeafArea {
		var err error
		if s.registry, err = s.client.ObjectTypes(ctx); err != nil {
			fmt.Fprintf(s.env.Stderr, "%s: the registry of object types could not be read. %s\n", name, explain(err, s.base))
			return false
		}
		s.columns = s.registry.Columns(s.workflow.ObjectTypes)
	}

	return true
}

// hasFiles says the folder has a photo, or an image it would not send.
func (s *session) hasFiles() bool {
	return len(s.check.Photos) > 0 || len(s.check.Left) > 0
}

// work counts the photos the run sends, follows, alone or in a batch, or
// reads the result of.
func (s *session) work() int {
	return len(s.plan.Send) + s.following() + len(s.plan.Collect)
}

// following counts the photos of earlier runs still under way.
func (s *session) following() int {
	n := len(s.plan.Follow)
	for _, batch := range s.plan.Batches {
		n += len(batch.Photos)
	}
	return n
}

// startWords says what the run is about to send and follow.
func (s *session) startWords() string {
	send := len(s.plan.Send)
	var parts []string
	if send > 0 {
		words := fmt.Sprintf("Sending %d %s", send, plural(send, "photo", "photos"))
		if s.batches {
			batches := (send + api.MaxBatchItems - 1) / api.MaxBatchItems
			words += fmt.Sprintf(" in %d %s of %s", batches, plural(batches, "batch", "batches"), folder.Name(s.workflow.ID))
		} else {
			words += " as analyses of " + folder.Name(s.workflow.ID)
		}
		parts = append(parts, words)
	}
	if n := len(s.plan.Batches); n > 0 {
		parts = append(parts, fmt.Sprintf("following %d %s of an earlier run", n, plural(n, "batch", "batches")))
	}
	if n := len(s.plan.Follow); n > 0 {
		parts = append(parts, fmt.Sprintf("following %d %s of an earlier run", n, plural(n, "analysis", "analyses")))
	}
	if len(parts) == 0 {
		return "Nothing to send"
	}

	return capitalise(strings.Join(parts, ", and "))
}

// paceWords says how the photos run.
func (s *session) paceWords() string {
	if s.batches {
		return "; the platform runs them, 10 at a time, whether this goes on or not"
	}
	return fmt.Sprintf(", up to %d at a time", s.options.AtOnce)
}

// code is the exit code before the run: a photo held for the next day,
// or for the next run by --limit, is one the next run goes on with.
func (s *session) code() int {
	if s.byDay > 0 || s.byLimit > 0 {
		return ExitAgain
	}
	return ExitOK
}

// printCheck says the check, and the day's analyses.
func (s *session) printCheck() {
	env := s.env
	printCheck(env, s.check, s.plan, s.notSent, s.toSend, s.following(), s.words())
	switch {
	case s.usageErr != nil:
		row(env.Stdout, "Today", fmt.Sprintf("this key's analyses could not be read (%s); counting none", strings.TrimSuffix(explain(s.usageErr, s.base), ".")))
	default:
		row(env.Stdout, "Today", dayWords(s.used, s.dailyLimit, s.batches, s.limitGiven))
	}
	if s.byLimit > 0 {
		fmt.Fprintf(env.Stdout, "%d %s for the next run, as --limit says.\n", s.byLimit, plural(s.byLimit, "photo waits", "photos wait"))
	}
	if s.byDay > 0 {
		fmt.Fprintf(env.Stdout, "%d %s for a run after midnight UTC, in %s: the day's analyses are used up.%s\n",
			s.byDay, plural(s.byDay, "photo waits", "photos wait"), untilMidnight(s.today), s.raiseNote())
	}
}

// printStart says what the run is about to do.
func (s *session) printStart() {
	if len(s.plan.Send)+s.following() > 0 {
		label, what, _ := strings.Cut(s.startWords(), " ")
		row(s.env.Stdout, label, what+s.paceWords())
	}
	if n := len(s.plan.Collect); n > 0 {
		row(s.env.Stdout, "Reading", fmt.Sprintf("the results of %d %s measured before", n, plural(n, "photo", "photos")))
	}
}

// start writes the record before the first photo is sent, so a folder
// that cannot take it is found before anything is.
func (s *session) start() error {
	s.record.API, s.record.Workflow = s.base, s.workflow.ID
	if err := s.record.Save(); err != nil {
		return fmt.Errorf("what is sent could not be recorded in %s: %v", filepath.Dir(s.record.Path()), folder.ReasonOf(err))
	}
	return nil
}

func (s *session) execute(ctx context.Context, report func(run.Event)) run.Result {
	return run.Run(ctx, s.client, s.record, s.plan, s.options, report)
}

// finish writes the table, whole, of every photo of the folder as it
// stands after the run.
func (s *session) finish(result run.Result) (folder.Summary, error) {
	why := append(append(append([]folder.Left{}, s.notSent...), result.NotSent...), s.held...)
	for _, rel := range result.Unsent {
		if result.Quota != nil {
			why = append(why, folder.Left{Rel: rel, Code: api.CodeQuotaExceeded, Reason: "the day's analyses were used up; run petiole measure again after midnight UTC"})
		} else {
			why = append(why, folder.Left{Rel: rel, Code: folder.CodeNotSent, Reason: "the run stopped before it was sent; run petiole measure again"})
		}
	}
	var summary folder.Summary
	var err error
	if s.mode != nil {
		summary, err = s.mode.finish(s, why)
	} else {
		summary, err = folder.WriteTable(s.check, s.record, why, s.columns)
	}
	if err != nil {
		return summary, fmt.Errorf("the table could not be written to %s: %v", summary.Path, folder.ReasonOf(err))
	}
	return summary, nil
}

// printEnd says what the run's table holds, and returns the exit code it
// calls for: a check's verdicts, or what was measured.
func (s *session) printEnd(summary folder.Summary) int {
	if s.mode != nil {
		return s.mode.printEnd(s, summary)
	}
	printTable(s.env, summary, s.registry)
	printVersions(s.env, s.record, s.workflow)

	return ExitOK
}

// runWords are the words a run is said in: its command, and what became
// of a photo that ended, measured or checked.
type runWords struct {
	command, done, notDone string
}

func (s *session) words() runWords {
	if s.mode != nil {
		return s.mode.commandWords()
	}
	return runWords{"petiole measure", "measured", "not measured"}
}

func printTable(env Env, summary folder.Summary, registry api.Registry) {
	if summary.Marked > 0 {
		row(env.Stdout, "Marked", near(filepath.Join(filepath.Dir(summary.Path), folder.MarkedDir))+": the photos, their leaves drawn")
	}
	row(env.Stdout, "Table", near(summary.Path))
	for _, line := range tableLines(summary, registry) {
		row(env.Stdout, "", line)
	}
}

// counts are a run's photos by how they ended.
type counts struct {
	measured, notMeasured, failed, refused, notSent, notRun int
	// sentAgain are those of notRun that the next run sends again
	// unasked: a batch's stop keeps the others for --again.
	sentAgain int
	// unread are those of measured whose result is still to be read.
	unread int
	// forGood are those of notSent that the next run does not send by
	// itself: a person should look at them first.
	forGood int
}

// tally counts a run's photos by how they ended, and says each in words,
// a photo's objects as the registry names them.
type tally struct {
	counts   counts
	registry api.Registry
	// mode says a photo's line as petiole check or correct says it.
	mode mode
	// figures are those of the leaves of the photo take said last; nil
	// when it said a photo without them.
	figures *leafFigures
}

func newTally(registry api.Registry, mode mode) *tally {
	return &tally{registry: registry, mode: mode}
}

// take counts an event and says its photo's line; "" for an event that
// has none.
func (t *tally) take(event run.Event) string {
	t.figures = nil
	switch event.Kind {
	case run.Ended:
		switch event.Entry.Status {
		case folder.StatusSucceeded:
			// A measured photo has its line once its result is read.
		case folder.StatusSkipped:
			t.counts.notRun++
			if event.Entry.Code != folder.CodeBatchStopped {
				t.counts.sentAgain++
			}
			return skippedWords(event.Entry)
		case folder.StatusCancelled:
			t.counts.notMeasured++
			return endWords(event.Entry)
		default:
			t.counts.failed++
			return endWords(event.Entry)
		}
	case run.Measured:
		t.counts.measured++
		if event.Reason != "" && !event.Entry.ResultGone {
			t.counts.unread++
		}
		if t.mode != nil && event.Reason == "" && event.Entry.Objects != nil && len(*event.Entry.Objects) > 0 {
			words, _ := t.mode.line(*event.Entry.Objects)
			return words
		}
		words, figures := measuredWords(event, t.registry)
		t.figures = figures
		return words
	case run.Refused:
		t.counts.refused++
		return "refused by the API: " + codeAndReason(event.Entry.Code, event.Entry.Reason)
	case run.NotSent:
		t.counts.notSent++
		if !event.Again {
			t.counts.forGood++
		}
		return "not sent: " + event.Reason
	}

	return ""
}

// codeDailyLimit: a photo that waits for the next day's analyses.
const codeDailyLimit = "daily_limit"

// measuredWords says what a measured photo's workflow found, and its
// leaves' figures when it found leaves: a photo that ended is measured
// unless its line says otherwise, so the line says only what was found.
// A result that could not be read says so.
func measuredWords(event run.Event, registry api.Registry) (string, *leafFigures) {
	var what string
	var figures *leafFigures
	switch {
	case event.Reason != "":
		return "measured; " + event.Reason, nil
	case event.Entry.Objects != nil:
		what, figures = objectWords(*event.Entry.Objects, registry)
	case event.Entry.Leaves == nil:
		return "measured", nil
	default:
		var areas []*float64
		for _, leaf := range *event.Entry.Leaves {
			areas = append(areas, leaf.AreaCM2)
		}
		what, figures = leafWords(areas, nil)
	}
	if event.Entry.Note != "" {
		if figures == nil {
			return what + "; " + event.Entry.Note, nil
		}
		figures.note = event.Entry.Note
		what = figures.words()
	}

	return what, figures
}

// leafWords says a photo's leaves, by their areas and their greenness:
// "2 leaves, 60.0 cm², DGCI 0.48 to 0.61", with their figures; or that no
// leaf was found, which has none.
func leafWords(areas []*float64, greenness []float64) (string, *leafFigures) {
	if len(areas) == 0 {
		return "no leaf was found", nil
	}
	figures := figuresOf(areas, greenness)

	return figures.words(), figures
}

// objectWords says what a workflow other than the leaf area found on a
// photo. Leaves are said as the leaf area's are, with their greenness
// when they carry it: "1 leaf, 42.7 cm², DGCI 0.53", and "(colours not
// corrected)" when they say so; the verdict of the colour they were
// corrected by is then left to the table. An object with a verdict says
// it and its reasons, "retake (blurred, pad_missing)", each named by its
// type when there are more. Any other is said by its type: "1 tray, 96
// tray cells".
func objectWords(objects []folder.Object, registry api.Registry) (string, *leafFigures) {
	if len(objects) == 0 {
		return "nothing was found", nil
	}
	type verdict struct{ objectType, words string }
	var verdicts []verdict
	var types []string
	counts := map[string]int{}
	var areas []*float64
	var greenness []float64
	uncorrected := false
	for _, object := range objects {
		if counts[object.Type] == 0 {
			types = append(types, object.Type)
		}
		counts[object.Type]++
		if object.Type == api.LeafObject {
			var area, dgci *float64
			json.Unmarshal(object.Properties["area_cm2"], &area)
			areas = append(areas, area)
			if json.Unmarshal(object.Properties[api.LeafDGCI], &dgci) == nil && dgci != nil {
				greenness = append(greenness, *dgci)
			}
			if folder.Text(object.Properties[folder.ColourCorrection]) == folder.NotCorrected {
				uncorrected = true
			}
		}
		if words := folder.Text(object.Properties["verdict"]); words != "" {
			if reasons := folder.Texts(object.Properties["reasons"]); len(reasons) > 0 {
				words += " (" + strings.Join(reasons, ", ") + ")"
			}
			verdicts = append(verdicts, verdict{object.Type, words})
		}
	}
	if len(greenness) > 0 {
		figures := figuresOf(areas, greenness)
		figures.uncorrected = uncorrected
		return figures.words(), figures
	}
	switch {
	case len(verdicts) == 1:
		return verdicts[0].words, nil
	case len(verdicts) > 1:
		var each []string
		for _, v := range verdicts {
			each = append(each, strings.TrimPrefix(registry.Label(v.objectType, 1), "1 ")+" "+v.words)
		}
		return strings.Join(each, "; "), nil
	case len(types) == 1 && types[0] == api.LeafObject:
		return leafWords(areas, nil)
	}
	var each []string
	for _, objectType := range types {
		each = append(each, registry.Label(objectType, counts[objectType]))
	}

	return strings.Join(each, ", "), nil
}

// dgciWords says leaves' greenness to two places: one, or the least to
// the most.
func dgciWords(values []float64) string {
	least, most := slices.Min(values), slices.Max(values)
	words := strconv.FormatFloat(least, 'f', 2, 64)
	if to := strconv.FormatFloat(most, 'f', 2, 64); to != words {
		words += " to " + to
	}

	return words
}

// tableWords is the table in a line, for the live view: where it is and
// what tableLines say of it.
func tableWords(summary folder.Summary, registry api.Registry) string {
	return summary.Path + ": " + strings.Join(tableLines(summary, registry), "; ") + "."
}

// tableLines say what the table holds, under where it is: how many photos
// were measured, with their leaves, their objects or their objects'
// verdicts, and those whose colours were not corrected; then how many
// were not, and why.
func tableLines(summary folder.Summary, registry api.Registry) []string {
	photos := fmt.Sprintf("%d %s", summary.Measured, plural(summary.Measured, "photo", "photos"))
	var text string
	var more []string
	switch {
	case summary.Objects == nil:
		text = fmt.Sprintf("%s measured, %d %s", photos, summary.Leaves, plural(summary.Leaves, "leaf", "leaves"))
	case summary.Objects[api.LeafObject] > 0:
		leaves := summary.Objects[api.LeafObject]
		text = fmt.Sprintf("%s measured, %d %s", photos, leaves, plural(leaves, "leaf", "leaves"))
		if summary.NotCorrected > 0 {
			text += fmt.Sprintf(", %d with colours not corrected", summary.NotCorrected)
		}
	case len(summary.Verdicts) > 0:
		verdicts := verdictWords(summary.Verdicts, registry)
		text = photos + " checked: " + verdicts[0]
		if len(verdicts) > 1 {
			text, more = photos+" checked", verdicts
		}
	default:
		text = photos + " measured"
		for _, objectType := range sortedKeys(summary.Objects) {
			text += ", " + registry.Label(objectType, summary.Objects[objectType])
		}
	}
	lines := append([]string{text}, more...)
	if summary.NotMeasured > 0 {
		lines = append(lines, fmt.Sprintf("%d not measured: %s", summary.NotMeasured, whyWords(summary.Why)))
	}

	return lines
}

// whyWords counts the photos not measured by their code, the most first:
// "2 no_markers, 1 image_type_not_allowed".
func whyWords(counts map[string]int) string {
	codes := sortedKeys(counts)
	sort.SliceStable(codes, func(i, j int) bool { return counts[codes[i]] > counts[codes[j]] })
	why := make([]string, len(codes))
	for i, code := range codes {
		why[i] = fmt.Sprintf("%d %s", counts[code], code)
	}

	return strings.Join(why, ", ")
}

// verdictWords counts the verdicts, the most first: "5 measurable, 2
// retake"; when more than one type of object has them, a line a type,
// under its name: "colour reference: 2 usable, 1 retake".
func verdictWords(verdicts map[string]map[string]int, registry api.Registry) []string {
	var groups []string
	for _, objectType := range sortedKeys(verdicts) {
		counts := verdicts[objectType]
		names := sortedKeys(counts)
		sort.SliceStable(names, func(i, j int) bool { return counts[names[i]] > counts[names[j]] })
		var each []string
		for _, name := range names {
			each = append(each, fmt.Sprintf("%d %s", counts[name], name))
		}
		group := strings.Join(each, ", ")
		if len(verdicts) > 1 {
			group = strings.TrimPrefix(registry.Label(objectType, 1), "1 ") + ": " + group
		}
		groups = append(groups, group)
	}

	return groups
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// dayWords says the key's analyses of today against the day's limit, as
// petiole measure counts them: the batches' photos a day, or the analyses
// sent alone. A limit that was not given is the platform's default, and
// is said so.
func dayWords(used, limit int, batches, given bool) string {
	of := "analyses"
	if batches {
		of = "batch photos"
	}
	note := "UTC; the platform's default"
	if given {
		note = "UTC"
	}

	return fmt.Sprintf("%s %s made, %s left of the %s %s a day (%s)",
		thousands(used), plural(used, "analysis", "analyses"), thousands(max(limit-used, 0)), thousands(limit), of, note)
}

// usedOn is how many of the key's analyses ended on day, UTC, whatever
// their workflow: the daily quota counts them all.
func usedOn(ctx context.Context, client *api.Client, day time.Time) (int, error) {
	date := day.Format(time.DateOnly)
	usage, err := client.Usage(ctx, date, date)
	if err != nil {
		return 0, err
	}
	used := 0
	for _, d := range usage.Days {
		used += d.Ended()
	}

	return used, nil
}

// printCheck says the folder's photos by what the run does with each
// kind, a count a line, and under those not sent, each with why.
func printCheck(env Env, check folder.Check, plan folder.Plan, notSent []folder.Left, toSend, following int, w runWords) {
	indent := countRows(env.Stdout, "Photos", []counted{
		{toSend, "to send"},
		{plan.Measured, w.done + " before"},
		{plan.NotMeasured - plan.Earlier, w.notDone + " before, and not sent again: the same photo would end the same way"},
		{plan.Earlier, "not measured by an earlier version of the measurement, and not sent again: the version live now may measure them"},
		{following, "still under way from an earlier run: followed, not sent again"},
		{plan.Stopped, "not run, as a batch stopped before them: --again sends them"},
		{check.Others, plural(check.Others, "other file, which is no image", "other files, which are no images") + ": left alone"},
		{len(notSent), "not sent"},
	})
	list := make([][2]string, len(notSent))
	for i, left := range notSent {
		list[i] = [2]string{left.Rel, left.Reason}
	}
	listRows(env.Stdout, indent+2, list)
}

// endWords says an analysis that ended without a measurement: cancelled,
// the workflow's own answer for a photo it cannot measure, or failed.
func endWords(entry folder.Entry) string {
	if entry.Status == folder.StatusCancelled {
		return "not measured: " + codeAndReason(entry.Code, entry.Reason)
	}

	return "failed: " + codeAndReason(entry.Code, entry.Reason) + "; the next run sends it again"
}

// codeAndReason says why, in the API's words, with its code to look up:
// "The photo does not show the pad (no_markers)".
func codeAndReason(code, reason string) string {
	reason = strings.TrimSuffix(strings.TrimSpace(reason), ".")
	switch {
	case code == "":
		return reason
	case reason == "":
		return code
	}

	return reason + " (" + code + ")"
}

// summarise says how the run ended, and returns its exit code.
func summarise(env Env, base string, record *folder.Record, result run.Result, c counts, detached bool, w runWords) int {
	var parts []string
	for _, part := range []struct {
		n     int
		words string
	}{
		{c.measured, w.done},
		{c.notMeasured, w.notDone},
		{c.failed, "failed"},
		{c.refused, "refused"},
		{c.notSent, "not sent"},
		{c.notRun, "not run"},
	} {
		if part.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", part.n, part.words))
		}
	}
	head := "Done"
	switch {
	case result.Err != nil || result.Quota != nil:
		head = "So far"
	case detached:
		head = "Detached"
	}
	if len(parts) == 0 {
		parts = []string{"none has ended"}
	}
	row(env.Stdout, head, fmt.Sprintf("%d sent: %s", result.Sent, strings.Join(parts, ", ")))

	unsent, running, waiting := len(result.Unsent), len(result.Running), len(result.Waiting)
	switch {
	case result.Quota != nil && unsent == 0:
		fmt.Fprintf(env.Stdout, "The day's analyses are used up: %s The batch waits, its photos uploaded: run %s again after midnight UTC, in %s, to start it, within a day of its making.\n",
			result.Quota.Detail, w.command, untilMidnight(time.Now().UTC()))
	case result.Quota != nil:
		fmt.Fprintf(env.Stdout, "The day's analyses are used up: %s %d %s not sent; run again after midnight UTC, in %s.\n",
			result.Quota.Detail, unsent, plural(unsent, "photo was", "photos were"), untilMidnight(time.Now().UTC()))
	case errors.Is(result.Err, context.Canceled):
		fmt.Fprintln(env.Stdout, "Stopped.")
	case len(result.Cancelled) > 0:
		fmt.Fprintf(env.Stdout, "Cancelled %s on the platform: %s.\n", plural(len(result.Cancelled), "the batch", "the batches"), strings.Join(result.Cancelled, ", "))
	case result.Err != nil:
		fmt.Fprintf(env.Stderr, "%s: %s\n", w.command, stopWords(result.Err, base))
	}
	if waiting > 0 && result.Quota == nil {
		fmt.Fprintf(env.Stdout, "%d %s in a batch that has not started, and runs nothing until the next run starts it: run `%s` again within a day of its making, or it expires and its photos are sent again.\n",
			waiting, plural(waiting, "photo waits", "photos wait"), w.command)
	}
	if (running > 0 && result.Quota == nil) || unsent > 0 {
		var what []string
		if running > 0 && result.Quota == nil {
			what = append(what, fmt.Sprintf("%d %s on the platform", running, plural(running, "analysis goes on running", "analyses go on running")))
		}
		if unsent > 0 && result.Quota == nil {
			what = append(what, fmt.Sprintf("%d %s not sent", unsent, plural(unsent, "photo was", "photos were")))
		}
		if len(what) > 0 {
			fmt.Fprintf(env.Stdout, "%s: run `%s` again to follow and send the rest.\n", capitalise(strings.Join(what, ", and ")), w.command)
		}
	}
	if c.failed > 0 || c.notSent > 0 || c.sentAgain > 0 {
		fmt.Fprintln(env.Stdout, "The next run sends again the photos that failed or were not sent.")
	}
	if c.unread > 0 {
		fmt.Fprintf(env.Stdout, "The next run reads the %d %s not read now.\n", c.unread, plural(c.unread, "result", "results"))
	}
	row(env.Stdout, "Record", near(record.Path()))

	return exitOf(result, c, detached)
}

// exitOf is how a run ended, as its exit code says it. 1: a person
// should look, at a photo the next run would not send by itself, at a
// batch that stopped as its first photos could not be measured, or at
// what stopped the run. 3: it is not finished, and running it again goes
// on from here. 0: every photo sent has ended; detached, every photo is
// sent and its batch started.
func exitOf(result run.Result, c counts, detached bool) int {
	interrupted := errors.Is(result.Err, context.Canceled) || errors.Is(result.Err, run.ErrLost)
	switch {
	case result.Err != nil && !interrupted, c.forGood > 0, c.notRun > c.sentAgain:
		return ExitFailed
	case interrupted, result.Quota != nil, len(result.Unsent) > 0, len(result.Waiting) > 0, len(result.Running) > 0 && !detached,
		c.failed > 0, c.notSent > 0, c.unread > 0, c.sentAgain > 0:
		return ExitAgain
	}

	return ExitOK
}

func untilMidnight(now time.Time) string {
	now = now.UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	left := midnight.Sub(now).Round(time.Minute)
	hours, minutes := int(left.Hours()), int(left.Minutes())%60
	if hours == 0 {
		return fmt.Sprintf("%d min", minutes)
	}

	return fmt.Sprintf("%d h %d min", hours, minutes)
}

func (s *session) raiseNote() string {
	if !s.limitGiven {
		return fmt.Sprintf(" If your organisation may start more than %s a day, say how many with --daily-limit.", thousands(s.dailyLimit))
	}

	return ""
}

// thousands writes a count as a person reads it: 5,000.
func thousands(n int) string {
	text := fmt.Sprint(n)
	for i := len(text) - 3; i > 0 && text[i-1] != '-'; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// batchLine says a batch's event in a line, after the word Batch: its id,
// then what became of it; "" for a photo's event.
func batchLine(event run.Event) string {
	b := event.BatchRecord
	// counts are the batch's photos by how they ended, without their
	// number, which the batch's first line said.
	counts := run.BatchWords(b)
	if _, after, found := strings.Cut(counts, ": "); found {
		counts = after
	}
	var words string
	switch event.Kind {
	case run.BatchMade:
		words = fmt.Sprintf("made for %d %s; uploading %s", b.Items, plural(b.Items, "photo", "photos"), plural(b.Items, "it", "them"))
	case run.BatchStarted:
		words = "started"
	case run.BatchCancelling:
		if b.Final() {
			// Cancelled at once: its end says so.
			return ""
		}
		words = "cancelling: its photos under way end; the rest are not run, at no cost"
	case run.BatchEnded:
		switch {
		case b.Status == folder.BatchExpired:
			words = "expired before it started; the next run sends its photos again"
		case b.Code != "":
			words = fmt.Sprintf("stopped, as more than half of its first 50 photos could not be measured: %s. %s. The photos it did not run cost nothing: check the photos, then petiole measure --again sends them.",
				codeAndReason(b.Code, b.Reason), capitalise(run.BatchWords(b)))
		case b.Status == folder.BatchCancelled:
			words = "cancelled: " + counts
		default:
			words = "ended: " + counts
		}
	default:
		return ""
	}

	return event.Batch + "  " + words
}

// skippedWords says why a batch did not run a photo.
func skippedWords(entry folder.Entry) string {
	switch entry.Code {
	case folder.CodeBatchStopped:
		return "not run, as its batch stopped; --again sends it"
	case folder.CodePhotoMissing:
		return "not run: the photo did not reach its batch; the next run sends it again"
	case folder.CodeBatchCancelled:
		return "not run: its batch was cancelled; the next run sends it again"
	}
	return "not run (" + entry.Code + ")"
}

func orNothing(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}

	return strings.Join(ids, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

func capitalise(text string) string {
	if text == "" {
		return text
	}

	return strings.ToUpper(text[:1]) + text[1:]
}
