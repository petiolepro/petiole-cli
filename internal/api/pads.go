package api

import (
	"context"
	"net/http"
)

// PadRegistry is every calibration pad a photo may show, legacy ones
// included, as GET /v1/pads gives it.
type PadRegistry struct {
	Version int   `json:"version"`
	Pads    []Pad `json:"pads"`
}

// Pad is a calibration pad, as far as the command reads it: its id and
// name, whether it is handed out today, its markers, its colour circles,
// what it gives a measurement, and where to get it.
type Pad struct {
	// ID says what is on it, as ring-4x4-olbm; a shorter id, as ring-4x4,
	// is its family's.
	ID      string `json:"id"`
	Version int    `json:"version"`
	Name    string `json:"name"`
	// Status is PadCurrent or PadLegacy.
	Status string `json:"status"`
	// Dictionary is the ArUco dictionary its markers are printed in.
	Dictionary string      `json:"dictionary"`
	Markers    []PadMarker `json:"markers"`
	Circles    []PadCircle `json:"circles"`
	// Provides is what it gives a measurement: PadScale always,
	// PadColour when its circles can be read.
	Provides []string `json:"provides"`
	// Print is where to print it; nil for a pad not printed at home.
	Print *PadPrint `json:"print"`
	// StoreURL is where to buy it, for a pad sold rather than printed.
	StoreURL string `json:"storeUrl,omitempty"`
}

// PadMarker is one of a pad's markers.
type PadMarker struct {
	ID     int     `json:"id"`
	SideMM float64 `json:"sideMm"`
}

// PadCircle is one of a pad's colour circles.
type PadCircle struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Role is PadColourRole or a neutral's.
	Role string `json:"role"`
	// ReferenceDGCI is the DGCI it stands for, on a pad whose two greens
	// give DGCI's line.
	ReferenceDGCI *float64 `json:"referenceDgci"`
}

// PadPrint is where to print a pad.
type PadPrint struct {
	Sheets []PadSheet `json:"sheets"`
	// ScaleBarMM is the length of the bar printed to check with a ruler;
	// nil on a PDF without one.
	ScaleBarMM *float64 `json:"scaleBarMm"`
}

// PadSheet is a PDF of a pad to print, at 100 %.
type PadSheet struct {
	Paper string `json:"paper"`
	URL   string `json:"url"`
}

// A pad's status, the dictionaries of its markers, and what it gives a
// measurement, as the API names them.
const (
	PadCurrent     = "current"
	PadLegacy      = "legacy"
	PadOriginal    = "DICT_ARUCO_ORIGINAL"
	Pad4x4         = "DICT_4X4_250"
	PadScale       = "scale"
	PadColour      = "color"
	PadColourRole  = "color"
	PadNeutralRole = "neutral"
)

// Pads reads the registry of calibration pads.
func (c *Client) Pads(ctx context.Context) (PadRegistry, error) {
	var registry PadRegistry
	err := c.send(ctx, call{method: http.MethodGet, path: "/v1/pads"}, &registry)

	return registry, err
}
