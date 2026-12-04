package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// sendTimeout bounds a request that sends an image. The API's own
// requests end at 60 s.
const sendTimeout = 2 * time.Minute

// AnalysisCreated is an analysis the API has accepted.
type AnalysisCreated struct {
	ID        string `json:"id"`
	Workflow  string `json:"workflow"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt"`
}

// Analysis is where an analysis stands, as far as the command line uses
// it. A null of the API is "" here.
type Analysis struct {
	ID       string `json:"id"`
	Workflow string `json:"workflow"`
	// Status is created, queued, started, running, succeeded, cancelled
	// or failed.
	Status string `json:"status"`
	// Final says no status follows: a failed attempt that is retried is
	// not final.
	Final bool `json:"final"`
	// Code says why it was cancelled, a domain outcome such as a photo
	// without the pad, or why it failed.
	Code   string `json:"code"`
	Reason string `json:"reason"`
	// Step is the step running, or the last that ran; nil before the
	// first.
	Step       *Step  `json:"step"`
	QueuedAt   string `json:"queuedAt"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
}

// Step is where an analysis is in its workflow: step 4 of 11.
type Step struct {
	Index int    `json:"index"`
	Count int    `json:"count"`
	Name  string `json:"name"`
}

// analysisList is one page of GET /v1/analyses.
type analysisList struct {
	Data    []Analysis `json:"data"`
	HasMore bool       `json:"hasMore"`
}

// AnalysisPage is a page of the organisation's analyses, newest first.
type AnalysisPage struct {
	Analyses []Analysis
	HasMore  bool
}

// Usage is the key's analyses that ended in a range of days, both
// included, as dates in UTC.
type Usage struct {
	From string     `json:"from"`
	To   string     `json:"to"`
	Days []UsageDay `json:"days"`
}

// UsageDay is the analyses of one workflow that ended on one day.
type UsageDay struct {
	Date      string `json:"date"`
	Workflow  string `json:"workflow"`
	Succeeded int    `json:"succeeded"`
	Cancelled int    `json:"cancelled"`
	Failed    int    `json:"failed"`
}

// Ended is how many analyses of the day ended, whatever their outcome.
func (d UsageDay) Ended() int {
	return d.Succeeded + d.Cancelled + d.Failed
}

// Image is a photo to analyse, sent in the request.
type Image struct {
	// Name is the file's name, without its folder.
	Name string
	// Type is its media type, which the API also tells by its first
	// bytes.
	Type string
	Data []byte
}

// NewAnalysis is an analysis to make of an image in the request.
type NewAnalysis struct {
	Workflow string
	Image    Image
	// Metadata is kept with the analysis and returned as it was sent; nil
	// for none.
	Metadata map[string]string
	// IdempotencyKey makes the request safe to send again: for a day the
	// same key answers what its first request made.
	IdempotencyKey string
}

// CreateAnalysis sends an image to be run through a workflow, as
// multipart/form-data.
func (c *Client) CreateAnalysis(ctx context.Context, analysis NewAnalysis) (AnalysisCreated, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("workflow", analysis.Workflow); err != nil {
		return AnalysisCreated{}, err
	}
	if analysis.Metadata != nil {
		metadata, err := json.Marshal(analysis.Metadata)
		if err != nil {
			return AnalysisCreated{}, err
		}
		if err := form.WriteField("metadata", string(metadata)); err != nil {
			return AnalysisCreated{}, err
		}
	}
	part := textproto.MIMEHeader{}
	part.Set("Content-Disposition", fmt.Sprintf(`form-data; name="image"; filename="%s"`, quoteEscaper.Replace(analysis.Image.Name)))
	part.Set("Content-Type", analysis.Image.Type)
	writer, err := form.CreatePart(part)
	if err != nil {
		return AnalysisCreated{}, err
	}
	if _, err := writer.Write(analysis.Image.Data); err != nil {
		return AnalysisCreated{}, err
	}
	if err := form.Close(); err != nil {
		return AnalysisCreated{}, err
	}

	header := http.Header{}
	if analysis.IdempotencyKey != "" {
		header.Set("Idempotency-Key", analysis.IdempotencyKey)
	}
	var created AnalysisCreated
	err = c.send(ctx, call{
		method:  http.MethodPost,
		path:    "/v1/analyses",
		body:    func() (io.Reader, string) { return bytes.NewReader(body.Bytes()), form.FormDataContentType() },
		header:  header,
		timeout: sendTimeout,
	}, &created)

	return created, err
}

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"", "\r", " ", "\n", " ")

// Analyses reads a page of the organisation's analyses of workflow,
// newest first: the page after the analysis after, or the first when it
// is "".
func (c *Client) Analyses(ctx context.Context, workflow, after string) (AnalysisPage, error) {
	query := url.Values{"workflow": {workflow}, "limit": {strconv.Itoa(pageSize)}}
	if after != "" {
		query.Set("startingAfter", after)
	}
	var page analysisList
	if err := c.send(ctx, call{method: http.MethodGet, path: "/v1/analyses", query: query}, &page); err != nil {
		return AnalysisPage{}, err
	}

	return AnalysisPage{Analyses: page.Data, HasMore: page.HasMore}, nil
}

// Analysis reads one analysis.
func (c *Client) Analysis(ctx context.Context, id string) (Analysis, error) {
	var analysis Analysis
	err := c.send(ctx, call{method: http.MethodGet, path: "/v1/analyses/" + url.PathEscape(id)}, &analysis)

	return analysis, err
}

// Usage reads the key's analyses that ended from one day to another, both
// included, as dates in UTC such as 2026-11-30.
func (c *Client) Usage(ctx context.Context, from, to string) (Usage, error) {
	var usage Usage
	err := c.send(ctx, call{method: http.MethodGet, path: "/v1/usage", query: url.Values{"from": {from}, "to": {to}}}, &usage)

	return usage, err
}
