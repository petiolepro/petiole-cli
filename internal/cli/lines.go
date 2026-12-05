package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/run"
)

// LinesSchema is the version of the lines of petiole measure --json. It
// changes when a field is taken away or changes its meaning, not when one
// is added.
const LinesSchema = 1

// The events of petiole measure --json, each a line's "event".
const (
	lineCheck           = "check"
	lineSent            = "sent"
	lineMeasured        = "measured"
	lineNotMeasured     = "not_measured"
	lineFailed          = "failed"
	lineRefused         = "refused"
	lineNotSent         = "not_sent"
	lineNotRun          = "not_run"
	lineBatchMade       = "batch_made"
	lineBatchStarted    = "batch_started"
	lineBatchCancelling = "batch_cancelling"
	lineBatchEnded      = "batch_ended"
	lineDone            = "done"
)

// A LineKind is an event of petiole measure --json: its name, what it
// says, and the line it is, whose fields the reference lists.
type LineKind struct {
	Event string
	About string
	shape any
}

// Lines are the events of petiole measure --json, in the order a run may
// write them. The lines are written from these types, and the reference
// lists their fields from them, so neither can say what the other does
// not.
var Lines = []LineKind{
	{lineCheck, "the folder's check, before anything is sent: what this run sends, what was measured before, and what it does not send, and why", checkLine{}},
	{lineSent, "a photo the API took: sent alone, as an analysis; in a batch, put to its upload", photoLine{}},
	{lineMeasured, "a photo measured, its result read: for leaf_area_v1, its leaves and their area; for any other workflow, its objects by type and their verdicts. reason says why its result could not be read", measuredLine{}},
	{lineNotMeasured, "a photo whose analysis ended without a measurement, with the API's code and reason, as one without the calibration pad", photoLine{}},
	{lineFailed, "a photo whose analysis failed; the next run sends it again", photoLine{}},
	{lineRefused, "a photo the API would not take, and would not take again", photoLine{}},
	{lineNotSent, "a photo that could not be sent in this run; again says the next run sends it by itself, and when it does not, a person should look", photoLine{}},
	{lineNotRun, "a photo its batch never ran, at no cost; again says the next run sends it, and when it does not, petiole measure --again does, once the photos are checked", photoLine{}},
	{lineBatchMade, "a batch made; its photos are then put to its uploads", batchEventLine{}},
	{lineBatchStarted, "a batch started: the platform runs it whether the command follows it or not", batchEventLine{}},
	{lineBatchCancelling, "a batch whose cancellation was asked for: its photos under way end, and the rest are not run", batchEventLine{}},
	{lineBatchEnded, "a batch that has ended, was cancelled or expired", batchEventLine{}},
	{lineDone, "the last line: how the run ended, its photos by outcome, its exit code, and where the table and the record are", doneLine{}},
}

// lineHead begins every line.
type lineHead struct {
	Schema int    `json:"schema"`
	Event  string `json:"event"`
}

func head(event string) lineHead {
	return lineHead{Schema: LinesSchema, Event: event}
}

type checkLine struct {
	lineHead
	Workflow string `json:"workflow"`
	Folder   string `json:"folder"`
	// ToSend counts the photos this run sends; Held, those it holds for
	// the next run, by --limit or the day's limit.
	ToSend            int        `json:"toSend"`
	Held              int        `json:"held"`
	Following         int        `json:"following"`
	MeasuredBefore    int        `json:"measuredBefore"`
	NotMeasuredBefore int        `json:"notMeasuredBefore"`
	NotRunBefore      int        `json:"notRunBefore"`
	Others            int        `json:"others"`
	NotSent           []leftLine `json:"notSent"`
	UsedToday         int        `json:"usedToday"`
	DailyLimit        int        `json:"dailyLimit"`
}

type leftLine struct {
	File   string `json:"file"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

type photoLine struct {
	lineHead
	File     string `json:"file"`
	Analysis string `json:"analysis,omitempty"`
	Batch    string `json:"batch,omitempty"`
	Code     string `json:"code,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Again    *bool  `json:"again,omitempty"`
}

type measuredLine struct {
	lineHead
	File     string `json:"file"`
	Analysis string `json:"analysis"`
	// Leaves and AreaCM2, the leaves' total area, are the leaf area's.
	Leaves  *int     `json:"leaves,omitempty"`
	AreaCM2 *float64 `json:"areaCm2,omitempty"`
	// Objects counts any other workflow's objects by type, and Verdicts
	// are those of its objects that carry one.
	Objects  map[string]int `json:"objects,omitempty"`
	Verdicts []verdictLine  `json:"verdicts,omitempty"`
	// Ready says, for petiole check, whether the photo is ready for the
	// workflow it was checked for.
	Ready  *bool  `json:"ready,omitempty"`
	Note   string `json:"note,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type verdictLine struct {
	Object  string   `json:"object"`
	Verdict string   `json:"verdict"`
	Reasons []string `json:"reasons"`
	// Workflows are those a readiness of petiole check is of.
	Workflows []string `json:"workflows,omitempty"`
}

type batchEventLine struct {
	lineHead
	Batch  string             `json:"batch"`
	Status string             `json:"status"`
	Photos int                `json:"photos"`
	Counts folder.BatchCounts `json:"counts"`
	Code   string             `json:"code,omitempty"`
	Reason string             `json:"reason,omitempty"`
}

type doneLine struct {
	lineHead
	Exit        int `json:"exit"`
	Sent        int `json:"sent"`
	Measured    int `json:"measured"`
	NotMeasured int `json:"notMeasured"`
	Failed      int `json:"failed"`
	Refused     int `json:"refused"`
	NotSent     int `json:"notSent"`
	NotRun      int `json:"notRun"`
	// Running are still under way on the platform; Waiting, in a batch
	// not started; Unsent, not reached by the run; Held, held for the
	// next run by --limit or the day's limit.
	Running int `json:"running"`
	Waiting int `json:"waiting"`
	Unsent  int `json:"unsent"`
	Held    int `json:"held"`
	// Stopped says what ended the run early: interrupted, the API lost,
	// the day's quota, or an error, whose words are Error.
	Stopped   string   `json:"stopped,omitempty"`
	Error     string   `json:"error,omitempty"`
	Cancelled []string `json:"cancelled,omitempty"`
	Table     string   `json:"table,omitempty"`
	Record    string   `json:"record"`
}

// lines writes petiole measure --json: a JSON line an event. A nil one
// writes nothing.
type lines struct {
	out *json.Encoder
	// checking says whether a photo is ready, for petiole check.
	checking *checking
}

func newLines(w io.Writer) *lines {
	out := json.NewEncoder(w)
	out.SetEscapeHTML(false)

	return &lines{out: out}
}

func (l *lines) write(line any) {
	if l != nil {
		l.out.Encode(line)
	}
}

// check writes the session's check.
func (l *lines) check(s *session) {
	if l == nil {
		return
	}
	line := checkLine{
		lineHead: head(lineCheck), Workflow: s.workflow.ID, Folder: s.check.Root,
		ToSend: len(s.plan.Send), Held: s.byLimit + s.byDay, Following: s.following(),
		MeasuredBefore: s.plan.Measured, NotMeasuredBefore: s.plan.NotMeasured, NotRunBefore: s.plan.Stopped,
		Others: s.check.Others, NotSent: []leftLine{}, UsedToday: s.used, DailyLimit: s.dailyLimit,
	}
	for _, left := range s.notSent {
		line.NotSent = append(line.NotSent, leftLine{File: left.Rel, Code: left.Code, Reason: left.Reason})
	}
	l.write(line)
}

// event writes a run's event, when it has a line.
func (l *lines) event(event run.Event) {
	if l == nil {
		return
	}
	entry := event.Entry
	photo := func(name string, again *bool) {
		l.write(photoLine{lineHead: head(name), File: event.Rel, Analysis: entry.Analysis, Batch: entry.Batch, Code: entry.Code, Reason: entry.Reason, Again: again})
	}
	batch := func(name string) {
		b := event.BatchRecord
		l.write(batchEventLine{lineHead: head(name), Batch: event.Batch, Status: b.Status, Photos: b.Items, Counts: b.Counts, Code: b.Code, Reason: b.Reason})
	}
	yes, no := true, false
	switch event.Kind {
	case run.Sent:
		l.write(photoLine{lineHead: head(lineSent), File: event.Rel, Analysis: entry.Analysis, Batch: entry.Batch})
	case run.Ended:
		switch entry.Status {
		case folder.StatusSucceeded:
			// Its line comes with its result.
		case folder.StatusCancelled:
			photo(lineNotMeasured, nil)
		case folder.StatusSkipped:
			again := &yes
			if entry.Code == folder.CodeBatchStopped {
				again = &no
			}
			photo(lineNotRun, again)
		default:
			photo(lineFailed, &yes)
		}
	case run.Refused:
		photo(lineRefused, nil)
	case run.NotSent:
		again := event.Again
		l.write(photoLine{lineHead: head(lineNotSent), File: event.Rel, Code: event.Code, Reason: event.Reason, Again: &again})
	case run.Measured:
		line := measuredLineOf(event)
		if l.checking != nil && event.Reason == "" && entry.Objects != nil && len(*entry.Objects) > 0 {
			ready := l.checking.judge(*entry.Objects).ready
			line.Ready = &ready
		}
		l.write(line)
	case run.BatchMade:
		batch(lineBatchMade)
	case run.BatchStarted:
		batch(lineBatchStarted)
	case run.BatchCancelling:
		batch(lineBatchCancelling)
	case run.BatchEnded:
		batch(lineBatchEnded)
	}
}

// measuredLineOf is a measured photo's line, from its result as the
// record keeps it.
func measuredLineOf(event run.Event) measuredLine {
	entry := event.Entry
	line := measuredLine{lineHead: head(lineMeasured), File: event.Rel, Analysis: entry.Analysis, Note: entry.Note, Reason: event.Reason}
	switch {
	case event.Reason != "":
	case entry.Leaves != nil:
		n := len(*entry.Leaves)
		line.Leaves = &n
		total, known := 0.0, false
		for _, leaf := range *entry.Leaves {
			if leaf.AreaCM2 != nil {
				total, known = total+*leaf.AreaCM2, true
			}
		}
		if known {
			line.AreaCM2 = &total
		}
	case entry.Objects != nil:
		line.Objects = map[string]int{}
		for _, object := range *entry.Objects {
			line.Objects[object.Type]++
			if verdict := folder.Text(object.Properties["verdict"]); verdict != "" {
				reasons := folder.Texts(object.Properties["reasons"])
				if reasons == nil {
					reasons = []string{}
				}
				line.Verdicts = append(line.Verdicts, verdictLine{Object: object.Type, Verdict: verdict, Reasons: reasons, Workflows: folder.Texts(object.Properties["workflows"])})
			}
		}
	}

	return line
}

// done writes the last line: how the run ended.
func (l *lines) done(s *session, result run.Result, c counts, summary folder.Summary, code int) {
	if l == nil {
		return
	}
	line := doneLine{
		lineHead: head(lineDone), Exit: code, Sent: result.Sent,
		Measured: c.measured, NotMeasured: c.notMeasured, Failed: c.failed, Refused: c.refused, NotSent: c.notSent, NotRun: c.notRun,
		Running: len(result.Running), Waiting: len(result.Waiting), Unsent: len(result.Unsent), Held: s.byLimit + s.byDay,
		Cancelled: result.Cancelled, Table: summary.Path, Record: s.record.Path(),
	}
	var apiErr *api.Error
	switch {
	case result.Quota != nil:
		line.Stopped = "quota"
	case errors.Is(result.Err, context.Canceled):
		line.Stopped = "interrupted"
	case errors.Is(result.Err, run.ErrLost):
		line.Stopped, line.Error = "lost", result.Err.Error()
	case result.Err != nil:
		line.Stopped, line.Error = "error", stopWords(result.Err, s.base)
		if errors.As(result.Err, &apiErr) && apiErr.Code != "" {
			line.Error = apiErr.Code + ": " + line.Error
		}
	}
	l.write(line)
}
