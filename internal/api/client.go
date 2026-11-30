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
	// (429) or fails for a moment (502, 503, 504).
	maxAttempts = 4
	// maxWait bounds one wait between attempts, whatever Retry-After says.
	maxWait = 15 * time.Second
	// maxBody bounds an answer read into memory.
	maxBody = 4 << 20
	// pageSize is the most a list returns at once.
	pageSize = 100
)

// Client calls the API with one key.
type Client struct {
	// BaseURL is the API's origin, DefaultBaseURL when empty.
	BaseURL string
	// Key is the API key, sent as a bearer token.
	Key string
	// UserAgent names the caller; the API's edge refuses a client that
	// names none of its own.
	UserAgent string
	// HTTP sends the requests; a client with a 30 s timeout when nil.
	HTTP *http.Client
	// Sleep waits between attempts; time.Sleep when nil.
	Sleep func(time.Duration)
}

// Workflow is a workflow the key may use, as far as the command line shows
// it.
type Workflow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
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

// Unauthorized reports whether err is the API refusing the key.
func Unauthorized(err error) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized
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
		if err := c.get(ctx, "/v1/workflows", query, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if !page.HasMore || len(page.Data) == 0 {
			return all, nil
		}
		after = page.Data[len(page.Data)-1].ID
	}
}

// get sends one GET and decodes its JSON answer into out, waiting and
// trying again when the API asks for it.
func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	target := strings.TrimRight(base, "/") + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	sleep := c.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}

	for attempt := 1; ; attempt++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", "Bearer "+c.Key)
		request.Header.Set("Accept", "application/json")
		if c.UserAgent != "" {
			request.Header.Set("User-Agent", c.UserAgent)
		}

		response, err := client.Do(request)
		if err != nil {
			return err
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, maxBody))
		response.Body.Close()
		if readErr != nil {
			return readErr
		}
		if response.StatusCode >= 200 && response.StatusCode < 300 {
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("the API's answer to GET %s is not what this version reads: %w", path, err)
			}
			return nil
		}

		apiErr := errorOf(response, body)
		if !retryable(response.StatusCode) || attempt == maxAttempts {
			return apiErr
		}
		wait := apiErr.RetryAfter
		if wait <= 0 {
			wait = time.Duration(attempt) * time.Second
		}
		sleep(min(wait, maxWait))
	}
}

func retryable(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}

	return false
}

// errorOf reads the API's problem from an answer that is not a success. An
// answer that is no problem, as the edge's own page, keeps its status
// alone.
func errorOf(response *http.Response, body []byte) *Error {
	apiErr := &Error{Status: response.StatusCode}
	if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds > 0 {
		apiErr.RetryAfter = time.Duration(seconds) * time.Second
	}
	var p problem
	if json.Unmarshal(body, &p) == nil && p.Code != "" {
		apiErr.Code, apiErr.Title, apiErr.Detail, apiErr.RequestID = p.Code, p.Title, p.Detail, p.RequestID
		return apiErr
	}
	apiErr.Title = http.StatusText(response.StatusCode)

	return apiErr
}
