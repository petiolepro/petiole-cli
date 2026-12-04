package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// MaxBatchItems is the most photos a batch takes.
const MaxBatchItems = 1000

// Batch is a batch of photos run through one workflow, as far as the
// command line uses it. A null of the API is "" here.
type Batch struct {
	ID       string `json:"id"`
	Workflow string `json:"workflow"`
	// Status is uploading, queued, running, ended, cancelled or expired.
	Status string `json:"status"`
	// Code and Reason say why a batch stopped before its last item.
	Code      string      `json:"code"`
	Reason    string      `json:"reason"`
	Counts    BatchCounts `json:"counts"`
	CreatedAt string      `json:"createdAt"`
	ExpiresAt string      `json:"expiresAt"`
	StartedAt string      `json:"startedAt"`
	// CancelRequestedAt is when its cancellation was asked for: a running
	// batch stays running until the photos under way have ended.
	CancelRequestedAt string `json:"cancelRequestedAt"`
	EndedAt           string `json:"endedAt"`
}

// BatchCounts is a batch's items by where they stand.
type BatchCounts struct {
	Total     int `json:"total"`
	Pending   int `json:"pending"`
	Succeeded int `json:"succeeded"`
	Cancelled int `json:"cancelled"`
	Failed    int `json:"failed"`
	Skipped   int `json:"skipped"`
}

// Ended counts the items that will not run again.
func (c BatchCounts) Ended() int {
	return c.Succeeded + c.Cancelled + c.Failed + c.Skipped
}

// NewBatch is a batch to make.
type NewBatch struct {
	Workflow string         `json:"workflow"`
	Items    []NewBatchItem `json:"items"`
	// Metadata is kept with the batch; nil for none.
	Metadata map[string]string `json:"metadata,omitempty"`
	// IdempotencyKey makes the request safe to send again.
	IdempotencyKey string `json:"-"`
}

// NewBatchItem is a photo of a batch to make.
type NewBatchItem struct {
	// CustomID names the item in the batch, its items and its results.
	CustomID    string            `json:"customId"`
	ContentType string            `json:"contentType"`
	SizeBytes   int64             `json:"sizeBytes"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// BatchUpload is where to PUT one item's photo.
type BatchUpload struct {
	CustomID string `json:"customId"`
	URL      string `json:"url"`
	// Headers are sent with the PUT exactly.
	Headers  map[string]string `json:"headers"`
	Received bool              `json:"received"`
}

// BatchItem is one photo of a batch, and its analysis.
type BatchItem struct {
	CustomID   string `json:"customId"`
	AnalysisID string `json:"analysisId"`
	// Status is pending, skipped, or its analysis's status.
	Status string `json:"status"`
	// Code says why it was skipped (photo_missing, batch_cancelled,
	// batch_stopped), or why its analysis was cancelled or failed.
	Code string `json:"code"`
}

type batchUploadList struct {
	Data    []BatchUpload `json:"data"`
	HasMore bool          `json:"hasMore"`
}

type batchItemList struct {
	Data    []BatchItem `json:"data"`
	HasMore bool        `json:"hasMore"`
}

// jsonBody is a call's body of value as JSON.
func jsonBody(value any) (func() (io.Reader, string), error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return func() (io.Reader, string) { return bytes.NewReader(data), "application/json" }, nil
}

func idempotency(key string) http.Header {
	header := http.Header{}
	if key != "" {
		header.Set("Idempotency-Key", key)
	}
	return header
}

// CreateBatch makes a batch of photos, which are then PUT to its uploads.
func (c *Client) CreateBatch(ctx context.Context, batch NewBatch) (Batch, error) {
	body, err := jsonBody(batch)
	if err != nil {
		return Batch{}, err
	}
	var made Batch
	err = c.send(ctx, call{method: http.MethodPost, path: "/v1/batches", body: body, header: idempotency(batch.IdempotencyKey)}, &made)

	return made, err
}

// Batch reads a batch.
func (c *Client) Batch(ctx context.Context, id string) (Batch, error) {
	var batch Batch
	err := c.send(ctx, call{method: http.MethodGet, path: "/v1/batches/" + url.PathEscape(id)}, &batch)

	return batch, err
}

// Batches reads the first page of the organisation's batches, newest
// first: whether the API has batches at all.
func (c *Client) Batches(ctx context.Context) ([]Batch, error) {
	var list struct {
		Data []Batch `json:"data"`
	}
	err := c.send(ctx, call{method: http.MethodGet, path: "/v1/batches", query: url.Values{"limit": {"1"}}}, &list)

	return list.Data, err
}

// BatchUploads reads every upload of a batch, in its items' order.
func (c *Client) BatchUploads(ctx context.Context, id string) ([]BatchUpload, error) {
	var all []BatchUpload
	after := ""
	for {
		query := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if after != "" {
			query.Set("startingAfter", after)
		}
		var page batchUploadList
		if err := c.send(ctx, call{method: http.MethodGet, path: "/v1/batches/" + url.PathEscape(id) + "/uploads", query: query}, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if !page.HasMore || len(page.Data) == 0 {
			return all, nil
		}
		after = page.Data[len(page.Data)-1].CustomID
	}
}

// BatchItems reads every item of a batch, in the order they were given.
func (c *Client) BatchItems(ctx context.Context, id string) ([]BatchItem, error) {
	var all []BatchItem
	after := ""
	for {
		query := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if after != "" {
			query.Set("startingAfter", after)
		}
		var page batchItemList
		if err := c.send(ctx, call{method: http.MethodGet, path: "/v1/batches/" + url.PathEscape(id) + "/items", query: query}, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if !page.HasMore || len(page.Data) == 0 {
			return all, nil
		}
		after = page.Data[len(page.Data)-1].CustomID
	}
}

// CancelBatch cancels a batch: its photos not yet run never are, at no
// cost, and those that ran keep their results. One not started is
// cancelled at once; one running stays running until the photos under
// way have ended. One that has ended is answered as it is, so the call
// may be repeated.
func (c *Client) CancelBatch(ctx context.Context, id string) (Batch, error) {
	var batch Batch
	err := c.send(ctx, call{method: http.MethodPost, path: "/v1/batches/" + url.PathEscape(id) + "/cancel", header: idempotency("petiole-cli-cancel-" + id)}, &batch)

	return batch, err
}

// StartBatch starts a batch whose photos are uploaded. A large batch may
// answer queued: called again, it goes on where it stopped.
func (c *Client) StartBatch(ctx context.Context, id string) (Batch, error) {
	var batch Batch
	err := c.send(ctx, call{method: http.MethodPost, path: "/v1/batches/" + url.PathEscape(id) + "/start", header: idempotency("petiole-cli-start-" + id)}, &batch)

	return batch, err
}

// Put sends a photo to a signed URL of an upload, with its headers
// exactly and nothing of the key: the URL is the storage's, not the
// API's. A moment's failure is tried again.
func (c *Client) Put(ctx context.Context, target string, headers map[string]string, data []byte) error {
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	for attempt := 1; ; attempt++ {
		status, err := c.put(ctx, client, target, headers, data)
		switch {
		case err == nil && status >= 200 && status < 300:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case err == nil && status < 500 && status != http.StatusTooManyRequests && status != http.StatusRequestTimeout:
			return fmt.Errorf("the storage refused the photo: %d %s", status, http.StatusText(status))
		case attempt == maxAttempts:
			if err == nil {
				err = fmt.Errorf("the storage answered %d %s", status, http.StatusText(status))
			}
			return err
		}
		if err := c.wait(ctx, time.Duration(attempt)*time.Second); err != nil {
			return err
		}
	}
}

func (c *Client) put(ctx context.Context, client *http.Client, target string, headers map[string]string, data []byte) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, maxBody))
	response.Body.Close()

	return response.StatusCode, nil
}
