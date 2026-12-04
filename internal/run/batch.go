package run

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// A batch goes through its stages in order: made, its photos put to its
// uploads, started, then followed until it ends. Once started, the
// platform runs it whether the command follows it or not.
const (
	stageMake = iota
	stageList
	stagePut
	stageStart
	stageFollow
	stageDone
)

// batchJob is one batch of the run: to make, or of an earlier run.
type batchJob struct {
	id    string
	stage int
	// photos are its photos in their order; byID, each by its customId.
	photos []folder.Send
	byID   map[string]folder.Send
	// puts are the uploads still to PUT; passes counts the lists of them.
	puts   []api.BatchUpload
	passes int
	// at is when the next step may be taken, after a wait.
	at time.Time
	// scanned is when its items were last read, and ended how many had
	// ended then.
	scanned time.Time
	ended   int
	// failing is since when its step has failed for a moment; zero when
	// the last try did not.
	failing time.Time
}

type putOutcome struct {
	job     *batchJob
	upload  api.BatchUpload
	err     error
	changed bool
}

// newBatchJobs cuts the photos to send into batches of size at most.
func newBatchJobs(sends []folder.Send, size int) []*batchJob {
	var jobs []*batchJob
	for start := 0; start < len(sends); start += size {
		job := &batchJob{stage: stageMake, byID: map[string]folder.Send{}}
		for _, send := range sends[start:min(len(sends), start+size)] {
			job.photos = append(job.photos, send)
			job.byID[CustomID(send.Rel)] = send
		}
		jobs = append(jobs, job)
	}

	return jobs
}

// followedBatch is a batch of an earlier run, at the stage its record
// says: its uploads finished and started if it was not, else followed.
func (r *runner) followedBatch(follow folder.FollowBatch) *batchJob {
	job := &batchJob{id: follow.ID, stage: stageFollow, byID: map[string]folder.Send{}}
	for _, send := range follow.Photos {
		job.photos = append(job.photos, send)
		job.byID[CustomID(send.Rel)] = send
	}
	switch r.record.Batches[follow.ID].Status {
	case folder.BatchUploading:
		job.stage = stageList
	case folder.BatchQueued:
		job.stage = stageStart
	}

	return job
}

// batchesBusy says a batch has a step to take or a photo being put.
func (r *runner) batchesBusy() bool {
	if r.putting > 0 {
		return true
	}
	for _, job := range r.jobs {
		if job.stage != stageDone && !(r.stopped && job.stage < stageFollow) && !(r.opts.Detach && job.stage == stageFollow) {
			return true
		}
	}

	return false
}

// advanceBatches takes the next step of the batch being made, one batch
// at a time, so its photos are put before the next is made.
func (r *runner) advanceBatches(ctx context.Context) {
	if r.stopped || r.result.Err != nil {
		return
	}
	for _, job := range r.jobs {
		if job.stage >= stageFollow {
			continue
		}
		if time.Now().Before(job.at) {
			return
		}
		switch job.stage {
		case stageMake:
			r.makeBatch(ctx, job)
		case stageList:
			r.listUploads(ctx, job)
		case stagePut:
			if len(job.puts) == 0 && r.putting == 0 {
				job.passes++
				job.stage = stageList
				// Once listed again, what did not arrive is put again; the
				// second time, the batch starts without it.
				if job.passes >= 2 {
					job.stage = stageStart
				}
			}
		case stageStart:
			r.startBatch(ctx, job)
		}
		return
	}
}

// maxCustomID is the longest customId a batch's item takes.
const maxCustomID = 128

// CustomID is a photo's name in its batch: its path inside the folder, as
// the platform's tables name it; a path too long for one, its start and a
// digest of it, unique as the path is.
func CustomID(rel string) string {
	runes := []rune(rel)
	if len(runes) <= maxCustomID {
		return rel
	}
	sum := sha256.Sum256([]byte(rel))

	return string(runes[:maxCustomID-17]) + "~" + hex.EncodeToString(sum[:])[:16]
}

// batchKey is a batch's Idempotency-Key: its photos and their attempts,
// and its workflow but the leaf area, as IdempotencyKey's.
func batchKey(workflow string, photos []folder.Send) string {
	hash := sha256.New()
	if workflow != folder.LeafArea {
		hash.Write([]byte(workflow + "\n"))
	}
	for _, send := range photos {
		hash.Write([]byte(send.Rel + "\n" + send.SHA256 + "\n" + strconv.Itoa(send.Attempt) + "\n"))
	}

	return "petiole-cli-batch-" + hex.EncodeToString(hash.Sum(nil))[:40]
}

func (r *runner) makeBatch(ctx context.Context, job *batchJob) {
	items := make([]api.NewBatchItem, len(job.photos))
	for i, send := range job.photos {
		file := send.Rel
		if len(file) > metadataFile {
			file = file[:metadataFile]
		}
		items[i] = api.NewBatchItem{CustomID: CustomID(send.Rel), ContentType: send.Type, SizeBytes: send.Size, Metadata: map[string]string{"file": file}}
	}
	batch, err := r.client.CreateBatch(ctx, api.NewBatch{Workflow: r.opts.Workflow, Items: items, IdempotencyKey: batchKey(r.opts.Workflow, job.photos)})
	r.heard(err)
	var apiErr *api.Error
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return
	case api.Absent(err):
		// An API without batches: every photo goes alone.
		r.withoutBatches()
		return
	case errors.As(err, &apiErr) && apiErr.Code == api.CodeConcurrencyLimit:
		// The organisation has 5 batches open: wait for one to end.
		job.at = time.Now().Add(max(apiErr.RetryAfter, 6*r.opts.Poll))
		return
	case api.Denied(err):
		r.stop(err)
		return
	case errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500:
		for _, send := range job.photos {
			r.notSent(send.Rel, apiErr.Code, "the batch was refused: "+explain(apiErr), false)
		}
		job.stage = stageDone
		return
	default:
		r.tries["batch"]++
		if r.tries["batch"] >= r.opts.Tries {
			r.stop(fmt.Errorf("a batch could not be made: %w", err))
			return
		}
		job.at = time.Now().Add(time.Duration(r.tries["batch"]) * r.opts.Poll)
		return
	}

	job.id = batch.ID
	r.record.Batches[batch.ID] = BatchRecordOf(batch, len(job.photos))
	for _, send := range job.photos {
		r.record.Photos[send.Rel] = &folder.Entry{
			SHA256:  send.SHA256,
			Bytes:   send.Size,
			ModTime: send.ModTime.UTC().Format(time.RFC3339Nano),
			Attempt: send.Attempt,
			Batch:   batch.ID,
			Status:  folder.StatusUploading,
			SentAt:  time.Now().UTC().Format(time.RFC3339),
		}
	}
	r.result.Sent += len(job.photos)
	r.save()
	r.report(Event{Kind: BatchMade, Batch: batch.ID, BatchRecord: *r.record.Batches[batch.ID]})
	job.stage = stageList
}

// withoutBatches sends the photos of the batches not made alone, as an
// API without batches takes them.
func (r *runner) withoutBatches() {
	for _, job := range r.jobs {
		if job.stage == stageMake {
			r.pending = append(r.pending, job.photos...)
			job.stage = stageDone
		}
	}
}

func (r *runner) listUploads(ctx context.Context, job *batchJob) {
	uploads, err := r.client.BatchUploads(ctx, job.id)
	r.heard(err)
	var apiErr *api.Error
	switch {
	case err == nil:
		job.failing = time.Time{}
	case ctx.Err() != nil:
		return
	case errors.As(err, &apiErr) && apiErr.Code == api.CodeBatchExpired:
		r.expired(job)
		return
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusConflict:
		// Started already: it is followed.
		job.stage = stageFollow
		return
	default:
		r.failed(job, "its uploads could not be listed", err)
		return
	}
	job.puts = nil
	for _, upload := range uploads {
		if !upload.Received {
			if _, ours := job.byID[upload.CustomID]; ours {
				job.puts = append(job.puts, upload)
			}
		}
	}
	job.stage = stagePut
	if len(job.puts) == 0 {
		job.stage = stageStart
	}
}

func (r *runner) startPuts(ctx context.Context) {
	if r.stopped {
		return
	}
	for _, job := range r.jobs {
		if job.stage != stagePut {
			continue
		}
		for len(job.puts) > 0 && r.putting < max(r.opts.Putting, 1) {
			upload := job.puts[0]
			job.puts = job.puts[1:]
			r.putting++
			r.report(Event{Kind: Sending, Rel: job.byID[upload.CustomID].Rel})
			go func() { r.puts <- r.put(ctx, job, upload) }()
		}
		return
	}
}

// put sends one photo to its upload. It runs on its own goroutine and
// changes nothing of the runner's.
func (r *runner) put(ctx context.Context, job *batchJob, upload api.BatchUpload) putOutcome {
	send := job.byID[upload.CustomID]
	data, err := os.ReadFile(send.Path)
	if err != nil {
		return putOutcome{job: job, upload: upload, err: readError{err}}
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != send.SHA256 || int64(len(data)) != send.Size {
		return putOutcome{job: job, upload: upload, changed: true}
	}

	return putOutcome{job: job, upload: upload, err: r.client.Put(ctx, upload.URL, upload.Headers, data)}
}

// took a photo put: what is not put now is put again when the uploads are
// listed again.
func (r *runner) tookPut(o putOutcome) {
	rel := o.job.byID[o.upload.CustomID].Rel
	entry := r.record.Photos[rel]
	var unread readError
	switch {
	case o.changed:
		r.notSent(rel, folder.CodeNotSent, "changed since it was put in its batch; the next run sends it again", true)
	case errors.As(o.err, &unread):
		r.notSent(rel, folder.CodeUnreadable, "could not be read: "+unread.Error(), false)
	case o.err != nil:
		// Put again on the next pass, if there is one.
	case entry != nil && entry.Batch == o.job.id:
		entry.Status = folder.StatusUploaded
		r.touch()
		r.report(Event{Kind: Sent, Rel: rel, Entry: *entry})
	}
}

func (r *runner) startBatch(ctx context.Context, job *batchJob) {
	batch, err := r.client.StartBatch(ctx, job.id)
	r.heard(err)
	var apiErr *api.Error
	switch {
	case err == nil:
		job.failing = time.Time{}
	case ctx.Err() != nil:
		return
	case errors.As(err, &apiErr) && apiErr.Code == api.CodeQuotaExceeded:
		// Nothing started: the batch waits, until it expires a day after
		// it was made, and the sending stops.
		r.result.Quota = apiErr
		r.stopped = true
		return
	case errors.As(err, &apiErr) && apiErr.Code == api.CodeBatchExpired:
		r.expired(job)
		return
	default:
		r.failed(job, "it could not be started", err)
		return
	}
	r.record.Batches[job.id] = BatchRecordOf(batch, len(job.photos))
	if batch.Status == folder.BatchQueued {
		// A large batch starts a part at a time: asked again, it goes on.
		job.at = time.Now().Add(r.opts.Poll)
		r.save()
		return
	}
	for _, send := range job.photos {
		if entry := r.record.Photos[send.Rel]; entry != nil && entry.Batch == job.id && (entry.Status == folder.StatusUploaded || entry.Status == folder.StatusUploading) {
			entry.Status = folder.StatusPending
		}
	}
	r.save()
	r.report(Event{Kind: BatchStarted, Batch: job.id, BatchRecord: *r.record.Batches[job.id]})
	job.stage = stageFollow
}

// cancelBatches cancels the run: nothing more is sent, nor put, nor
// made, and each batch made is cancelled. A batch not started is
// cancelled at once; one running ends once its photos under way have,
// and is followed until then.
func (r *runner) cancelBatches(ctx context.Context) {
	r.cancel = nil
	r.stopped = true
	for _, job := range r.jobs {
		if job.id == "" || job.stage == stageDone {
			continue
		}
		batch, err := r.client.CancelBatch(ctx, job.id)
		r.heard(err)
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return
		case api.Missing(err):
			r.stop(&BatchMissingError{Batch: job.id, Record: r.record.Path()})
			return
		default:
			r.stop(fmt.Errorf("batch %s could not be cancelled: %w", job.id, err))
			return
		}
		r.record.Batches[job.id] = BatchRecordOf(batch, len(job.photos))
		job.stage, job.puts, job.scanned = stageFollow, nil, time.Time{}
		r.result.Cancelled = append(r.result.Cancelled, job.id)
		r.touch()
		r.report(Event{Kind: BatchCancelling, Batch: job.id, BatchRecord: *r.record.Batches[job.id]})
	}
	r.save()
}

// failed takes the error of a batch's step that the step has no answer
// of its own to. The key refused stops the run, and so does a batch the
// API has not for this key, or an answer that asking again will not
// change. A moment's failure is tried again at the next poll, for
// Options.Lost at most: a step is never asked for without end.
func (r *runner) failed(job *batchJob, what string, err error) {
	var apiErr *api.Error
	switch {
	case api.Denied(err):
		r.stop(err)
	case api.Missing(err):
		r.stop(&BatchMissingError{Batch: job.id, Record: r.record.Path()})
	case errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500 &&
		apiErr.Status != http.StatusRequestTimeout && apiErr.Status != http.StatusTooManyRequests:
		r.stop(fmt.Errorf("batch %s: %s: %w", job.id, what, err))
	case job.failing.IsZero():
		job.failing = time.Now()
		job.at = time.Now().Add(r.opts.Poll)
	case time.Since(job.failing) > r.opts.Lost:
		r.stop(fmt.Errorf("batch %s: %s for %s: %w", job.id, what, time.Since(job.failing).Round(time.Second), err))
	default:
		job.at = time.Now().Add(r.opts.Poll)
	}
}

// BatchMissingError: the API has no batch of the record's for this key.
// A batch is never deleted, so it is another organisation's: the folder
// was sent with a key of that one.
type BatchMissingError struct {
	Batch string
	// Record is where the folder's record is kept.
	Record string
}

func (e *BatchMissingError) Error() string {
	return fmt.Sprintf("the API has no batch %s for this key: the folder was sent with a key of another organisation. "+
		"Sign in with a key of that organisation to follow it; or move %s away, and the folder's photos are sent afresh", e.Batch, e.Record)
}

// expired: a batch not started within a day. Its photos are sent again by
// the next run.
func (r *runner) expired(job *batchJob) {
	if record := r.record.Batches[job.id]; record != nil {
		record.Status = folder.BatchExpired
	}
	r.save()
	for _, send := range job.photos {
		r.notSent(send.Rel, api.CodeBatchExpired, "its batch expired before it started; the next run sends it again", true)
	}
	job.stage = stageDone
}

// followBatches reads each batch followed, and its items when they have
// moved on: the photos that ended are recorded and reported, and those
// measured have their results read.
func (r *runner) followBatches(ctx context.Context) {
	if r.opts.Detach {
		return
	}
	for _, job := range r.jobs {
		if job.stage != stageFollow || r.result.Err != nil {
			continue
		}
		batch, err := r.client.Batch(ctx, job.id)
		r.heard(err)
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return
		default:
			r.failed(job, "it could not be read", err)
			continue
		}
		record := BatchRecordOf(batch, len(job.photos))
		r.record.Batches[job.id] = record
		final := record.Final()
		moved := batch.Counts.Ended() != job.ended || job.scanned.IsZero()
		if !final && !(moved && time.Since(job.scanned) >= r.opts.ItemScan) {
			job.failing = time.Time{}
			r.touch()
			continue
		}
		items, err := r.client.BatchItems(ctx, job.id)
		r.heard(err)
		switch {
		case err == nil:
			job.failing = time.Time{}
		case ctx.Err() != nil:
			return
		default:
			r.failed(job, "its photos could not be read", err)
			continue
		}
		job.scanned, job.ended = time.Now(), batch.Counts.Ended()
		r.takeItems(job, items, record)
		r.touch()
		if final {
			job.stage = stageDone
			r.report(Event{Kind: BatchEnded, Batch: job.id, BatchRecord: *record})
		}
	}
}

// takeItems records where each photo of a batch stands, and reports those
// that moved on or ended. A failed analysis of a batch still running may
// be tried again, so it has ended only with its batch.
func (r *runner) takeItems(job *batchJob, items []api.BatchItem, batch *folder.BatchRecord) {
	for _, item := range items {
		send, ours := job.byID[item.CustomID]
		entry := r.record.Photos[send.Rel]
		if !ours || entry == nil || entry.Batch != job.id || entry.Ended() {
			continue
		}
		rel := send.Rel
		if item.AnalysisID != "" {
			entry.Analysis = item.AnalysisID
		}
		status := item.Status
		ended := status == folder.StatusSucceeded || status == folder.StatusCancelled || status == folder.StatusSkipped ||
			(status == folder.StatusFailed && batch.Final())
		if !ended {
			if status == folder.StatusFailed {
				status = folder.StatusRunning
			}
			if entry.Status != status {
				entry.Status = status
				r.report(Event{Kind: Changed, Rel: rel, Entry: *entry})
			}
			continue
		}
		entry.Status, entry.Code = status, item.Code
		r.stamp(entry)
		if status == folder.StatusSkipped && item.Code == folder.CodeBatchStopped {
			entry.Reason = batch.Reason
		}
		switch {
		case status == folder.StatusSucceeded:
			r.report(Event{Kind: Ended, Rel: rel, Entry: *entry})
			r.toCollect = append(r.toCollect, collect{rel: rel, path: send.Path, analysis: entry.Analysis})
		case (status == folder.StatusCancelled || status == folder.StatusFailed) && entry.Analysis != "":
			// An item says its code; its result, the reason in words. Its
			// line waits for the reason, as a measured photo's for its
			// result.
			r.toCollect = append(r.toCollect, collect{rel: rel, path: send.Path, analysis: entry.Analysis, outcome: true})
		default:
			r.report(Event{Kind: Ended, Rel: rel, Entry: *entry})
		}
	}
}

// BatchRecordOf is a batch as the record keeps it.
func BatchRecordOf(batch api.Batch, items int) *folder.BatchRecord {
	if batch.Counts.Total > 0 {
		items = batch.Counts.Total
	}
	return &folder.BatchRecord{
		Status:    batch.Status,
		Code:      batch.Code,
		Reason:    batch.Reason,
		Items:     items,
		Counts:    folder.BatchCounts{Pending: batch.Counts.Pending, Succeeded: batch.Counts.Succeeded, Cancelled: batch.Counts.Cancelled, Failed: batch.Counts.Failed, Skipped: batch.Counts.Skipped},
		CreatedAt: batch.CreatedAt,
		ExpiresAt: batch.ExpiresAt,
		StartedAt: batch.StartedAt,
		EndedAt:   batch.EndedAt,
		// When its cancellation was asked for, while it runs on.
		CancelRequestedAt: batch.CancelRequestedAt,
	}
}

// BatchWords says a batch's photos by where they stand.
func BatchWords(b folder.BatchRecord) string {
	var parts []string
	add := func(n int, words string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, words))
		}
	}
	add(b.Counts.Succeeded, "measured")
	add(b.Counts.Cancelled, "not measured")
	add(b.Counts.Failed, "failed")
	add(b.Counts.Skipped, "not run")
	add(b.Counts.Pending, "waiting")
	if len(parts) == 0 {
		return fmt.Sprintf("%d photos", b.Items)
	}

	return fmt.Sprintf("%d photos: %s", b.Items, strings.Join(parts, ", "))
}
