// Package api is the part of the Petiole API the command line calls, over
// net/http. It is written by hand and kept to the API's own description:
// openapi.yaml beside it is the public spec of the release it was written
// for, and contract_test.go checks every path, parameter and field this
// package uses against it.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is production. There is no other environment for a key
// made on platform.petiole.pro.
const DefaultBaseURL = "https://api.petiole.pro"

const (
	// maxAttempts is how often a request is sent when the API asks to wait
	// (429 rate_limited) or fails for a moment (502, 503, 504).
	maxAttempts = 4
	// maxWait bounds one wait between attempts, whatever Retry-After says.
	maxWait = 15 * time.Second
	// maxBody bounds an answer read into memory.
	maxBody = 4 << 20
	// pageSize is the most a list returns at once.
	pageSize = 100
	// readTimeout bounds a request that sends no image.
	readTimeout = 30 * time.Second
)

// Client calls the API with one key. One client may be used by several
// goroutines at once.
type Client struct {
	// BaseURL is the API's origin, DefaultBaseURL when empty.
	BaseURL string
	// Key is the API key, sent as a bearer token.
	Key string
	// UserAgent names the caller; the API's edge refuses a client that
	// names none of its own.
	UserAgent string
	// HTTP sends the requests; http.DefaultClient when nil. Each request
	// is bounded by a timeout of its own.
	HTTP *http.Client
	// Sleep waits between attempts; a wait that ends with the context
	// when nil.
	Sleep func(time.Duration)
	// Pace spaces the requests, when not nil.
	Pace *Pacer
}

// Workflow is a workflow the key may use, as far as the command line uses
// it.
type Workflow struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Inputs      WorkflowInputs `json:"inputs"`
	// ObjectTypes are the object types its results hold, such as leaf.
	ObjectTypes []string `json:"objectTypes"`
	// AlgorithmVersion is the version of the measurement it runs now.
	AlgorithmVersion string `json:"algorithmVersion"`
}

// WorkflowInputs is what a workflow takes.
type WorkflowInputs struct {
	// MimeTypes are the image types it takes, told by an image's first
	// bytes.
	MimeTypes []string `json:"mimeTypes"`
	// MaxSizeBytes is the largest image it takes.
	MaxSizeBytes int64 `json:"maxSizeBytes"`
	// RequiresCalibrationPad says whether a photo must show the pad.
	RequiresCalibrationPad bool `json:"requiresCalibrationPad"`
	// Pad is what the photo must show of the pad: the pads it takes and
	// what they give its measurement; nil when it needs no pad, or the
	// API does not say.
	Pad *WorkflowPad `json:"pad,omitempty"`
}

// WorkflowPad is the pads a workflow takes, by their ids in GET /v1/pads,
// and what they must give its measurement, as a pad's provides says it.
type WorkflowPad struct {
	Designs []string `json:"designs"`
	Needs   []string `json:"needs"`
}

// workflowList is one page of GET /v1/workflows.
type workflowList struct {
	Data    []Workflow `json:"data"`
	HasMore bool       `json:"hasMore"`
}

// problem is the API's error body, application/problem+json.
type problem struct {
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Detail    string `json:"detail"`
	Code      string `json:"code"`
	RequestID string `json:"requestId"`
}

// Error is an answer of the API that is not a success.
type Error struct {
	// Status is the HTTP status.
	Status int
	// Code is the API's own code, such as authentication_required; ""
	// when the answer was not the API's, as when its edge refused the
	// request.
	Code      string
	Title     string
	Detail    string
	RequestID string
	// RetryAfter is how long the API asked to wait; 0 when it did not.
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	text := fmt.Sprintf("%d", e.Status)
	if e.Code != "" {
		text += " " + e.Code
	}
	if e.Title != "" {
		text += ": " + e.Title
	}
	if e.Detail != "" {
		text += " " + e.Detail
	}

	return text
}

// The API's codes that the command line acts on, as its spec names them.
// Any other is said to the person as the API said it.
const (
	// CodeRateLimited: the organisation's requests of the minute are used
	// up; the same request is taken a moment later.
	CodeRateLimited = "rate_limited"
	// CodeQuotaExceeded: the day's analyses, or the day's batch photos,
	// are used up until midnight UTC.
	CodeQuotaExceeded = "quota_exceeded"
	// CodeConcurrencyLimit: the organisation has as many analyses running,
	// or batches open, as it may.
	CodeConcurrencyLimit = "concurrency_limit_exceeded"
	// CodeBatchExpired: a batch not started within a day of its making.
	CodeBatchExpired = "batch_expired"
	// CodeIdempotencyKeyInUse: the first request with the key still runs.
	CodeIdempotencyKeyInUse = "idempotency_key_in_use"
	// CodeIdempotencyKeyMismatch: the key was used for another request.
	CodeIdempotencyKeyMismatch = "idempotency_key_mismatch"
	// CodeNotFound: the API has no such thing for this key.
	CodeNotFound = "not_found"
)

// Denied reports whether err is the API refusing the key (401), or what
// the key asks (403): the same request will be refused again, so a run
// stops at it.
func Denied(err error) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) && (apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden)
}

// Missing reports whether err is the API having no such thing for this
// key (404): none, another organisation's, or one of a workflow the key
// may not use.
func Missing(err error) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// Absent reports whether err is the API not having the operation at all
// (404 or 405 on a list), as an API older than its batches.
func Absent(err error) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) && (apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusMethodNotAllowed)
}

// Workflows lists every workflow the key may use, in the API's order.
func (c *Client) Workflows(ctx context.Context) ([]Workflow, error) {
	var all []Workflow
	after := ""
	for {
		query := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if after != "" {
			query.Set("startingAfter", after)
		}
		var page workflowList
		if err := c.send(ctx, call{method: http.MethodGet, path: "/v1/workflows", query: query}, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if !page.HasMore || len(page.Data) == 0 {
			return all, nil
		}
		after = page.Data[len(page.Data)-1].ID
	}
}

// call is one request of the API.
type call struct {
	method string
	path   string
	query  url.Values
	// body makes the request's body afresh for each attempt, with its
	// content type; nil for none.
	body   func() (io.Reader, string)
	header http.Header
	// timeout bounds each attempt; readTimeout when 0.
	timeout time.Duration
	// status, when not nil, takes the HTTP status of a success.
	status *int
}

// send makes a call and decodes its JSON answer into out, waiting and
// trying again when the API asks for it.
func (c *Client) send(ctx context.Context, request call, out any) error {
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	target := strings.TrimRight(base, "/") + request.path
	if len(request.query) > 0 {
		target += "?" + request.query.Encode()
	}
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	timeout := request.timeout
	if timeout == 0 {
		timeout = readTimeout
	}

	for attempt := 1; ; attempt++ {
		if c.Pace != nil {
			if err := c.Pace.Wait(ctx); err != nil {
				return err
			}
		}
		status, header, body, err := c.attempt(ctx, client, target, request, timeout)
		if err != nil {
			return err
		}
		if status >= 200 && status < 300 {
			if request.status != nil {
				*request.status = status
			}
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("the API's answer to %s %s is not what this version reads: %w", request.method, request.path, err)
			}
			return nil
		}

		apiErr := errorOf(status, header, body)
		if !retryable(apiErr) || attempt == maxAttempts {
			return apiErr
		}
		wait := apiErr.RetryAfter
		if wait <= 0 {
			wait = time.Duration(attempt) * time.Second
		}
		wait = min(wait, maxWait)
		if c.Pace != nil && apiErr.Code == CodeRateLimited {
			// The organisation's requests are used up for now: every
			// request of this client waits, not this one alone.
			c.Pace.Hold(wait)
		}
		if err := c.wait(ctx, wait); err != nil {
			return err
		}
	}
}

// attempt sends a call once and reads its answer.
func (c *Client) attempt(ctx context.Context, client *http.Client, target string, request call, timeout time.Duration) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var body io.Reader
	contentType := ""
	if request.body != nil {
		body, contentType = request.body()
	}
	req, err := http.NewRequestWithContext(ctx, request.method, target, body)
	if err != nil {
		return 0, nil, nil, err
	}
	for name, values := range request.header {
		req.Header[name] = values
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}

	response, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBody))
	if err != nil {
		return 0, nil, nil, err
	}

	return response.StatusCode, response.Header, data, nil
}

func (c *Client) wait(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		c.Sleep(d)
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// retryable says whether an answer is one to wait out and send again: the
// rate limit, a moment's failure, or a repeat that came while the first
// request with its Idempotency-Key still ran. The day's quota and the
// organisation's cap on analyses at once are not: they are the caller's
// to handle.
func retryable(apiErr *Error) bool {
	switch apiErr.Status {
	case http.StatusTooManyRequests:
		return apiErr.Code == CodeRateLimited || apiErr.Code == ""
	case http.StatusConflict:
		return apiErr.Code == CodeIdempotencyKeyInUse
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}

	return false
}

// errorOf reads the API's problem from an answer that is not a success. An
// answer that is no problem, as the edge's own page, keeps its status
// alone.
func errorOf(status int, header http.Header, body []byte) *Error {
	apiErr := &Error{Status: status}
	if seconds, err := strconv.Atoi(header.Get("Retry-After")); err == nil && seconds > 0 {
		apiErr.RetryAfter = time.Duration(seconds) * time.Second
	}
	var p problem
	if json.Unmarshal(body, &p) == nil && p.Code != "" {
		apiErr.Code, apiErr.Title, apiErr.Detail, apiErr.RequestID = p.Code, p.Title, p.Detail, p.RequestID
		return apiErr
	}
	apiErr.Title = http.StatusText(status)

	return apiErr
}

// An Answer is how the API answered one request: when it was sent, how
// long the answer took, its status, and the API's time, as its Date
// header says, to the second; zero when it sent none.
type Answer struct {
	Sent   time.Time
	Took   time.Duration
	Status int
	Date   time.Time
}

// Answer asks the API once for a page of the key's workflows, and says
// how it answered, a refusal of the key among them. err is only that it
// did not answer.
func (c *Client) Answer(ctx context.Context) (Answer, error) {
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	target := strings.TrimRight(base, "/") + "/v1/workflows?" + url.Values{"limit": {"1"}}.Encode()
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	answer := Answer{Sent: time.Now()}
	status, header, _, err := c.attempt(ctx, client, target, call{method: http.MethodGet, path: "/v1/workflows"}, readTimeout)
	answer.Took = time.Since(answer.Sent)
	if err != nil {
		return answer, err
	}
	answer.Status = status
	if date, err := http.ParseTime(header.Get("Date")); err == nil {
		answer.Date = date
	}

	return answer, nil
}
