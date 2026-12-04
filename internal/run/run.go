// Package run sends a folder's photos as analyses and follows them to
// their end: a few at a time, inside the API's limits, with every change
// written to the folder's record as it happens.
package run

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// Options says how a run goes.
type Options struct {
	Workflow string
	// Version is the version of the workflow's measurement live now, as
	// the API's list of workflows says; "" when it does not. A photo the
	// measurement ends without measuring keeps it in the record.
	Version string
	// AtOnce bounds the analyses that have not ended, under the
	// organisation's cap, 10 unless it was raised.
	AtOnce int
	// Sending bounds the photos being sent at once.
	Sending int
	// Poll is the time between two reads of the statuses.
	Poll time.Duration
	// Lag is how long an analysis may be missing from the list, which
	// trails it by a moment, before it is asked for by its id.
	Lag time.Duration
	// Tries is how often a photo is sent in one run when the API cannot
	// take it for a moment.
	Tries int
	// Lost is how long the API may not answer before the run stops.
	Lost time.Duration
	// Collecting bounds the results being read, and their photos drawn,
	// at once.
	Collecting int
	// Batches sends the photos as batches of at most BatchSize, Putting
	// of them put to their uploads at once, and reads a batch's items at
	// most each ItemScan while it moves on. Without, each photo goes
	// alone.
	Batches   bool
	BatchSize int
	Putting   int
	ItemScan  time.Duration
	// Detach leaves once every photo is sent and every batch started,
	// without following them nor reading results: the next run follows
	// them, as it does after a run that was stopped.
	Detach bool
	// Cancel, once it is closed, cancels the run: nothing more is sent,
	// and each batch it made or follows is cancelled, its photos not yet
	// run never run, at no cost. The batches are followed until they are
	// cancelled, and the photos that ran have their results read.
	Cancel <-chan struct{}
}

// Defaults are a run's options: 8 analyses at once of the organisation's
// 10, so its other keys and users are not shut out.
func Defaults(workflow string) Options {
	return Options{
		Workflow: workflow, AtOnce: 8, Sending: 3, Poll: 5 * time.Second, Lag: 45 * time.Second, Tries: 3, Lost: 2 * time.Minute, Collecting: 2,
		BatchSize: api.MaxBatchItems, Putting: 4, ItemScan: 30 * time.Second,
	}
}

// Kind is what happened to a photo.
type Kind int

const (
	// Sending: the photo is being sent.
	Sending Kind = iota
	// Sent: the API accepted the photo as an analysis.
	Sent
	// Ended: its analysis ended; Entry.Status says how.
	Ended
	// Refused: the API would not take the photo, and would not take it
	// again.
	Refused
	// NotSent: the photo could not be sent in this run, for Reason.
	NotSent
	// Measured: a measured photo's result was read and its leaves drawn,
	// with Entry.Leaves; or, with Reason, it could not be.
	Measured
	// Changed: its analysis moved on, to Entry.Status and Step.
	Changed
	// BatchMade, BatchStarted and BatchEnded: a batch, Batch, as
	// BatchRecord has it. BatchCancelling: its cancellation was asked for.
	BatchMade
	BatchStarted
	BatchEnded
	BatchCancelling
)

// Event is a photo's change, as it happens.
type Event struct {
	Kind  Kind
	Rel   string
	Entry folder.Entry
	// Reason says why a photo was not sent, or why its result was not
	// read, and Code names why a photo was not sent.
	Reason string
	Code   string
	// Again says of a photo not sent that the next run sends it again by
	// itself; when not, a person should look at it first.
	Again bool
	// Step is where a running analysis is: "step 2 of 5".
	Step string
	// Batch and BatchRecord are a batch's event's.
	Batch       string
	BatchRecord folder.BatchRecord
}

// Result is how a run ended.
type Result struct {
	// Sent counts the photos sent in this run.
	Sent int
	// NotSent are the photos that could not be sent, each for a reason
	// of its own.
	NotSent []folder.Left
	// Unsent are the photos the run did not come to: the quota, the key,
	// the network or an interrupt stopped it first.
	Unsent []string
	// Running are the photos whose analysis had not ended when the run
	// stopped: sent alone, or in a batch that has started, they go on
	// running on the platform.
	Running []string
	// Waiting are the photos of a batch that had not started when the run
	// stopped, put or still to put: the batch runs nothing until the
	// next run finishes its uploads and starts it, and expires a day
	// after its making.
	Waiting []string
	// Quota is the API's answer when the day's quota was used up.
	Quota *api.Error
	// Cancelled are the batches cancelled in this run, by Options.Cancel.
	Cancelled []string
	// Err stopped the run early: the key refused, the record not
	// written, the API lost, or the context done.
	Err error
}

// ErrLost: the API did not answer for Options.Lost.
var ErrLost = errors.New("the API did not answer")

// flight is an analysis that has not ended.
type flight struct {
	rel string
	// recent says it was sent in this run, so the list's first pages
	// hold it.
	recent bool
	since  time.Time
	asked  time.Time
	// step is the step last reported.
	step string
}

// collect is a measured photo whose result is to be read; with outcome,
// a photo not measured whose reason is.
type collect struct {
	rel, path, analysis string
	outcome             bool
}

type collected struct {
	collect
	// version is the version of the measurement that measured it, as
	// its result names it.
	version      string
	leaves       []folder.Leaf
	objects      []folder.Object
	marked       string
	note         string
	code, reason string
	gone         bool
	err          error
}

type outcome struct {
	send    folder.Send
	created api.AnalysisCreated
	bytes   int64
	at      time.Time
	err     error
}

// readError is a photo that could not be read here.
type readError struct{ err error }

func (e readError) Error() string { return e.err.Error() }

type runner struct {
	client  *api.Client
	record  *folder.Record
	opts    Options
	report  func(Event)
	pending []folder.Send
	tries   map[string]int
	flights map[string]*flight
	sending int
	done    chan outcome
	// toCollect are the measured photos whose result is to be read.
	toCollect  []collect
	collecting int
	collected  chan collected
	// hold is when sending may go on, after the cap or the network
	// asked to wait.
	hold      time.Time
	stopped   bool
	listWorks bool
	lastHeard time.Time
	result    Result
	// cancelSends ends the photos being sent, when the run stops for an
	// error: what the API took of them, the next run's same key finds.
	cancelSends context.CancelFunc
	// jobs are the run's batches; putting counts the photos being put to
	// their uploads.
	jobs    []*batchJob
	putting int
	puts    chan putOutcome
	// cancel is Options.Cancel until it is taken, then nil.
	cancel <-chan struct{}
	// dirty: the record has changes that are written at most each
	// saveEvery; saved is when it was last written.
	dirty bool
	saved time.Time
}

// saveEvery bounds how often changes that cost nothing to lose are
// written: a folder of a thousand photos is not written whole a thousand
// times.
const saveEvery = time.Second

// Run sends plan's photos, follows them and the analyses plan follows to
// their end, and writes each change to record. It returns when every
// analysis has ended, or when it cannot go on.
func Run(ctx context.Context, client *api.Client, record *folder.Record, plan folder.Plan, opts Options, report func(Event)) Result {
	r := &runner{
		client:    client,
		record:    record,
		opts:      opts,
		report:    report,
		pending:   slices.Clone(plan.Send),
		tries:     map[string]int{},
		flights:   map[string]*flight{},
		done:      make(chan outcome),
		collected: make(chan collected),
		puts:      make(chan putOutcome),
		listWorks: true,
		lastHeard: time.Now(),
	}
	for _, follow := range plan.Follow {
		r.flights[follow.Analysis] = &flight{rel: follow.Rel}
	}
	for _, follow := range plan.Batches {
		r.jobs = append(r.jobs, r.followedBatch(follow))
	}
	if opts.Batches && len(r.pending) > 0 {
		r.jobs = append(r.jobs, newBatchJobs(r.pending, max(min(opts.BatchSize, api.MaxBatchItems), 1))...)
		r.pending = nil
	}
	for _, c := range plan.Collect {
		r.toCollect = append(r.toCollect, collect{rel: c.Rel, path: c.Path, analysis: c.Analysis})
	}
	if r.report == nil {
		r.report = func(Event) {}
	}
	r.cancel = opts.Cancel
	sendCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.cancelSends = cancel
	r.loop(ctx, sendCtx)

	for _, send := range r.pending {
		r.result.Unsent = append(r.result.Unsent, send.Rel)
	}
	for _, f := range r.flights {
		r.result.Running = append(r.result.Running, f.rel)
	}
	for _, job := range r.jobs {
		for _, send := range job.photos {
			switch entry := r.record.Photos[send.Rel]; {
			case job.stage == stageMake:
				r.result.Unsent = append(r.result.Unsent, send.Rel)
			case entry != nil && entry.Batch == job.id && (entry.Status == folder.StatusUploading || entry.Status == folder.StatusUploaded):
				r.result.Waiting = append(r.result.Waiting, send.Rel)
			case entry != nil && entry.Batch == job.id && !entry.Ended():
				r.result.Running = append(r.result.Running, send.Rel)
			}
		}
	}
	slices.Sort(r.result.Running)
	slices.Sort(r.result.Waiting)

	return r.result
}

func (r *runner) loop(ctx, sendCtx context.Context) {
	ticker := time.NewTicker(r.opts.Poll)
	defer ticker.Stop()
	defer func() {
		if r.result.Err != nil {
			r.cancelSends()
		}
		r.drain()
	}()
	for {
		// Asked before a step is taken: a batch of an earlier run is not
		// put to nor started, only cancelled.
		select {
		case <-r.cancel:
			r.cancelBatches(ctx)
		default:
		}
		if r.result.Err != nil {
			return
		}
		r.advanceBatches(sendCtx)
		r.startPuts(sendCtx)
		r.startSends(sendCtx)
		r.startCollects(sendCtx)
		following := len(r.flights) > 0 || len(r.toCollect) > 0
		if r.sending == 0 && r.collecting == 0 && (!following || r.opts.Detach) && (len(r.pending) == 0 || r.stopped) && !r.batchesBusy() {
			return
		}
		select {
		case <-ctx.Done():
			r.stop(ctx.Err())
			return
		case o := <-r.done:
			r.sending--
			r.took(ctx, o)
		case c := <-r.collected:
			r.collecting--
			r.read(ctx, c)
		case p := <-r.puts:
			r.putting--
			r.heard(p.err)
			r.tookPut(p)
		case <-r.cancel:
			r.cancelBatches(ctx)
		case <-ticker.C:
			if len(r.flights) > 0 && !r.opts.Detach {
				r.poll(ctx)
			}
			r.followBatches(ctx)
			if since := time.Since(r.lastHeard); since > r.opts.Lost {
				r.stop(fmt.Errorf("%w for %s", ErrLost, since.Round(time.Second)))
			}
		}
		if r.result.Err != nil {
			return
		}
		if r.dirty && time.Since(r.saved) >= saveEvery {
			r.save()
		}
	}
}

// stop ends the run for err; what is being sent is waited for.
func (r *runner) stop(err error) {
	r.stopped = true
	if r.result.Err == nil {
		r.result.Err = err
	}
}

// drain waits for the photos being sent and the results being read, and
// records what they got.
func (r *runner) drain() {
	r.stopped = true
	for r.sending > 0 || r.collecting > 0 || r.putting > 0 {
		select {
		case o := <-r.done:
			r.sending--
			r.took(context.Background(), o)
		case c := <-r.collected:
			r.collecting--
			r.read(context.Background(), c)
		case p := <-r.puts:
			r.putting--
			r.tookPut(p)
		}
	}
	r.save()
}

func (r *runner) startCollects(ctx context.Context) {
	for len(r.toCollect) > 0 && !r.opts.Detach && r.result.Err == nil && r.collecting < max(r.opts.Collecting, 1) {
		job := r.toCollect[0]
		r.toCollect = r.toCollect[1:]
		r.collecting++
		go func() { r.collected <- r.collect(ctx, job) }()
	}
}

func (r *runner) startSends(ctx context.Context) {
	for len(r.pending) > 0 && !r.stopped && time.Now().After(r.hold) &&
		r.sending < r.opts.Sending && len(r.flights)+r.sending < r.opts.AtOnce {
		send := r.pending[0]
		r.pending = r.pending[1:]
		r.sending++
		r.report(Event{Kind: Sending, Rel: send.Rel})
		go func() { r.done <- r.send(ctx, send) }()
	}
}

// IdempotencyKey is a photo's key for one attempt of a workflow: a send
// repeated before it was recorded, by a retry or by the next run, answers
// the analysis the first made, and is counted once. The API refuses a key
// used for another request, so the same photo sent to two workflows has
// two keys. The leaf area's keys are those of 0.2.0, which named no
// workflow, so a run it began is followed on.
func IdempotencyKey(workflow, rel, digest string, attempt int) string {
	text := rel + "\n" + digest + "\n" + strconv.Itoa(attempt)
	if workflow != folder.LeafArea {
		text = workflow + "\n" + text
	}
	sum := sha256.Sum256([]byte(text))
	return "petiole-cli-" + hex.EncodeToString(sum[:])[:48]
}

// metadataFile bounds the path kept with an analysis, inside the API's
// 4096 bytes of metadata.
const metadataFile = 1000

// send sends one photo. It runs on its own goroutine and changes nothing
// of the runner's.
func (r *runner) send(ctx context.Context, send folder.Send) outcome {
	data, err := os.ReadFile(send.Path)
	if err != nil {
		return outcome{send: send, err: readError{err}}
	}
	// What is sent is what is recorded, if the photo changed since the
	// check.
	sum := sha256.Sum256(data)
	send.SHA256 = hex.EncodeToString(sum[:])
	file := send.Rel
	if len(file) > metadataFile {
		file = file[:metadataFile]
	}
	created, err := r.client.CreateAnalysis(ctx, api.NewAnalysis{
		Workflow:       r.opts.Workflow,
		Image:          api.Image{Name: filepath.Base(send.Path), Type: send.Type, Data: data},
		Metadata:       map[string]string{"file": file},
		IdempotencyKey: IdempotencyKey(r.opts.Workflow, send.Rel, send.SHA256, send.Attempt),
	})

	return outcome{send: send, created: created, bytes: int64(len(data)), at: time.Now(), err: err}
}

// heard notes that the API answered, if err is none or the API's own.
func (r *runner) heard(err error) {
	var apiErr *api.Error
	if err == nil || errors.As(err, &apiErr) {
		r.lastHeard = time.Now()
	}
}

// took records what a send got.
func (r *runner) took(ctx context.Context, o outcome) {
	send := o.send
	r.heard(o.err)
	entry := &folder.Entry{
		SHA256:  send.SHA256,
		Bytes:   send.Size,
		ModTime: send.ModTime.UTC().Format(time.RFC3339Nano),
		Attempt: send.Attempt,
	}
	if o.err == nil {
		entry.Bytes = o.bytes
		entry.Analysis = o.created.ID
		entry.Status = o.created.Status
		entry.SentAt = o.at.UTC().Format(time.RFC3339)
		entry.CreatedAt = o.created.CreatedAt
		r.record.Photos[send.Rel] = entry
		r.flights[o.created.ID] = &flight{rel: send.Rel, recent: true, since: time.Now()}
		r.result.Sent++
		r.save()
		r.report(Event{Kind: Sent, Rel: send.Rel, Entry: *entry})
		return
	}

	var apiErr *api.Error
	var unread readError
	switch {
	case errors.As(o.err, &unread):
		r.notSent(send.Rel, folder.CodeUnreadable, "could not be read: "+unread.Error(), false)
	case ctx.Err() != nil || errors.Is(o.err, context.Canceled):
		r.pending = append([]folder.Send{send}, r.pending...)
	case !errors.As(o.err, &apiErr):
		r.later(send, o.err.Error())
	case apiErr.Code == api.CodeQuotaExceeded:
		r.pending = append([]folder.Send{send}, r.pending...)
		r.result.Quota = apiErr
		r.stopped = true
	case apiErr.Code == api.CodeConcurrencyLimit:
		// The organisation's other keys and users run analyses too.
		r.pending = append([]folder.Send{send}, r.pending...)
		wait := apiErr.RetryAfter
		if wait <= 0 {
			wait = 10 * time.Second
		}
		r.hold = time.Now().Add(wait)
	case api.Denied(apiErr):
		r.pending = append([]folder.Send{send}, r.pending...)
		r.stop(apiErr)
	case apiErr.Code == api.CodeIdempotencyKeyMismatch:
		// Another request was made with this attempt's key: the next run
		// sends with the next.
		if old := r.record.Photos[send.Rel]; old != nil && old.SHA256 == send.SHA256 {
			kept := *old
			kept.Attempt = send.Attempt
			entry = &kept
		}
		r.record.Photos[send.Rel] = entry
		r.save()
		r.notSent(send.Rel, apiErr.Code, explain(apiErr), true)
	case apiErr.Status >= 400 && apiErr.Status < 500:
		entry.Status = folder.StatusRefused
		entry.Code = apiErr.Code
		entry.Reason = apiErr.Detail
		if entry.Reason == "" {
			entry.Reason = apiErr.Title
		}
		r.record.Photos[send.Rel] = entry
		r.save()
		r.report(Event{Kind: Refused, Rel: send.Rel, Entry: *entry})
	default:
		r.later(send, explain(apiErr))
	}
}

// later puts a photo the API could not take for a moment back at the end
// of the queue, and holds sending a while; after Tries, it is not sent.
func (r *runner) later(send folder.Send, reason string) {
	r.tries[send.Rel]++
	if r.tries[send.Rel] >= r.opts.Tries {
		r.notSent(send.Rel, folder.CodeNotSent, "could not be sent: "+reason, true)
		return
	}
	r.pending = append(r.pending, send)
	r.hold = time.Now().Add(time.Duration(r.tries[send.Rel]) * r.opts.Poll)
}

// notSent: a photo could not be sent in this run, for code and reason;
// again says the next run sends it again by itself.
func (r *runner) notSent(rel, code, reason string, again bool) {
	r.result.NotSent = append(r.result.NotSent, folder.Left{Rel: rel, Code: code, Reason: reason})
	r.report(Event{Kind: NotSent, Rel: rel, Code: code, Reason: reason, Again: again})
}

// listPages bounds the pages of the list read in one poll.
const listPages = 5

// poll reads the statuses of the analyses that have not ended: from the
// list of the organisation's analyses, newest first, a page of 100 in
// one request; and one by one those the list has not shown, once it has
// had time to, and those of an earlier run, which may be far down it.
func (r *runner) poll(ctx context.Context) {
	found := map[string]api.Analysis{}
	oldest := ""
	for id, f := range r.flights {
		if f.recent && (oldest == "" || id < oldest) {
			oldest = id
		}
	}
	if r.listWorks && oldest != "" {
		after := ""
		for range listPages {
			page, err := r.client.Analyses(ctx, r.opts.Workflow, after)
			r.heard(err)
			if err != nil {
				var apiErr *api.Error
				if api.Denied(err) {
					r.stop(err)
					return
				}
				if errors.As(err, &apiErr) {
					switch apiErr.Status {
					case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
						r.listWorks = false
					}
				}
				break
			}
			for _, analysis := range page.Analyses {
				if r.flights[analysis.ID] != nil {
					found[analysis.ID] = analysis
				}
			}
			if !page.HasMore || len(page.Analyses) == 0 || len(found) == len(r.flights) {
				break
			}
			after = page.Analyses[len(page.Analyses)-1].ID
			if after <= oldest {
				break
			}
		}
	}

	ids := make([]string, 0, len(r.flights))
	for id := range r.flights {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	now := time.Now()
	for _, id := range ids {
		f := r.flights[id]
		if _, ok := found[id]; ok {
			continue
		}
		if f.recent && r.listWorks && (now.Sub(f.since) < r.opts.Lag || now.Sub(f.asked) < r.opts.Lag/2) {
			continue
		}
		if !f.recent && now.Sub(f.asked) < r.opts.Lag/2 {
			continue
		}
		f.asked = now
		analysis, err := r.client.Analysis(ctx, id)
		r.heard(err)
		switch {
		case err == nil:
			found[id] = analysis
		case api.Missing(err):
			// An analysis can be deleted, and is then sent again.
			found[id] = api.Analysis{ID: id, Status: folder.StatusFailed, Final: true, Code: api.CodeNotFound, Reason: "The API no longer has this analysis."}
		case api.Denied(err):
			r.stop(err)
			return
		}
	}

	for _, id := range ids {
		if analysis, ok := found[id]; ok {
			r.update(id, analysis)
		}
	}
}

// update records an analysis's status, and its end.
func (r *runner) update(id string, analysis api.Analysis) {
	f := r.flights[id]
	entry := r.record.Photos[f.rel]
	if entry == nil || entry.Analysis != id {
		delete(r.flights, id)
		return
	}
	changed := false
	set := func(field *string, value string) {
		if value != "" && *field != value {
			*field = value
			changed = true
		}
	}
	set(&entry.Status, analysis.Status)
	set(&entry.QueuedAt, analysis.QueuedAt)
	set(&entry.StartedAt, analysis.StartedAt)
	set(&entry.FinishedAt, analysis.FinishedAt)
	if analysis.Final {
		entry.Code = analysis.Code
		entry.Reason = analysis.Reason
		r.stamp(entry)
		delete(r.flights, id)
	}
	step := ""
	if analysis.Step != nil && analysis.Step.Count > 0 {
		step = fmt.Sprintf("step %d of %d", analysis.Step.Index, analysis.Step.Count)
	}
	if changed || analysis.Final {
		r.touch()
	}
	if !analysis.Final && (changed || step != f.step) {
		f.step = step
		r.report(Event{Kind: Changed, Rel: f.rel, Entry: *entry, Step: step})
	}
	if analysis.Final {
		r.report(Event{Kind: Ended, Rel: f.rel, Entry: *entry})
		if entry.Status == folder.StatusSucceeded {
			r.toCollect = append(r.toCollect, collect{rel: f.rel, path: filepath.Join(r.record.Root(), filepath.FromSlash(f.rel)), analysis: id})
		}
	}
}

// touch notes a change of the record that is written with the next save,
// within saveEvery.
func (r *runner) touch() {
	r.dirty = true
}

// save writes the record now: what would cost an analysis or a batch to
// lose, such as an id the API gave.
func (r *runner) save() {
	r.dirty, r.saved = false, time.Now()
	if err := r.record.Save(); err != nil {
		r.stop(fmt.Errorf("%s could not be written: %w", r.record.Path(), err))
	}
}

// explain says an answer of the API in words.
func explain(apiErr *api.Error) string {
	text := apiErr.Code
	if text == "" {
		text = strconv.Itoa(apiErr.Status)
	}
	if apiErr.Detail != "" {
		return text + ": " + apiErr.Detail
	}
	if apiErr.Title != "" {
		return text + ": " + apiErr.Title
	}

	return text
}
