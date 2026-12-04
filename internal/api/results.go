package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// AnalysisResult is an analysis's outcome: the manifest of a succeeded
// one, or the code and reason of one that was cancelled or failed.
type AnalysisResult struct {
	ID     string          `json:"id"`
	Status string          `json:"status"`
	Code   string          `json:"code"`
	Reason string          `json:"reason"`
	Result *ResultManifest `json:"result"`
	// Ended says the analysis has ended: the API answered 200. While it
	// runs, 202 with its status only.
	Ended bool `json:"-"`
}

// ResultManifest is what an analysis measured.
type ResultManifest struct {
	// AlgorithmVersion is the version of the measurement that measured
	// it.
	AlgorithmVersion string         `json:"algorithmVersion"`
	Objects          []ResultObject `json:"objects"`
}

// ResultObject is one object measured, its properties named and typed by
// its object type in the API's registry (GET /v1/object-types).
type ResultObject struct {
	ObjectType string `json:"objectType"`
	// ObjectTypeVersion is the version of the object type its properties
	// follow.
	ObjectTypeVersion int                        `json:"objectTypeVersion"`
	ObjectID          string                     `json:"objectId"`
	Properties        map[string]json.RawMessage `json:"properties"`
}

// AnalysisResult reads an analysis's result. A result is kept 30 days;
// after that the API answers 404.
func (c *Client) AnalysisResult(ctx context.Context, id string) (AnalysisResult, error) {
	var result AnalysisResult
	status := 0
	err := c.send(ctx, call{method: http.MethodGet, path: "/v1/analyses/" + url.PathEscape(id) + "/result", status: &status}, &result)
	result.Ended = status == http.StatusOK

	return result, err
}

// LeafObject is the object type of a leaf, and LeafVersion the version
// of its properties the command reads.
const (
	LeafObject  = "leaf"
	LeafVersion = 2
)

// LeafDGCI is a leaf's greenness, its dark green colour index, which a
// leaf of version 3 carries when its workflow measures colour.
const LeafDGCI = "dgci"

// LeafProperties are the properties of a leaf the command reads.
var LeafProperties = []string{"area_cm2", "perimeter_cm", "confidence", "bbox", "polygons"}
