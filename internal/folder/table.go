package folder

import (
	"bytes"
	"encoding/csv"
	"path/filepath"
	"sort"
	"strconv"
)

// TableName is the table of results, in Out.
const TableName = "results.csv"

// A Column is one of the table's: its name, the unit of its values or the
// values it takes, and what it holds.
type Column struct {
	Name   string   `json:"name"`
	Unit   string   `json:"unit,omitempty"`
	Values []string `json:"values,omitempty"`
	About  string   `json:"about"`
}

// Columns are the table's, in order: the folder runner's, so the same
// folder gives the same table whichever measured it. The header is written
// from them, and so is the reference the docs render.
var Columns = []Column{
	{Name: "file", About: "the photo's path inside the folder, its folders joined by /"},
	{Name: "leaf", About: "the leaf's number on the photo, as the marked photo numbers it; empty on the row of a photo not measured"},
	{Name: "area_cm2", Unit: "cm²", About: "the leaf's area"},
	{Name: "perimeter_cm", Unit: "cm", About: "the length of the leaf's outline"},
	{Name: "scale_px_per_cm", Unit: "px/cm", About: "the photo's pixels to the centimetre, derived from the leaf: the square root of its outline's area in pixels over its area in cm²"},
	{Name: "confidence", About: "how sure the detection of the leaf is, from 0 to 1"},
	{Name: "status", Values: []string{statusMeasured, statusNotMeasured}, About: "whether the row is a leaf measured or a photo not measured"},
	{Name: "reason", About: "on the row of a photo not measured, why: a code, then a colon and its words"},
	{Name: "analysis", About: "the id of the analysis that measured the photo; empty when none was made"},
}

// columnNames is the table's header.
func columnNames() []string {
	names := make([]string, len(Columns))
	for i, column := range Columns {
		names[i] = column.Name
	}

	return names
}

// The codes of a photo that is not measured, beside the API's and the
// check's.
const (
	CodeNotSent       = "not_sent"
	CodeRunning       = "still_running"
	CodeFailed        = "failed"
	CodeNoLeaf        = "no_leaf"
	CodeResultUnread  = "result_not_read"
	CodeResultGone    = "result_gone"
	CodeNotStarted    = "not_started"
	statusMeasured    = "measured"
	statusNotMeasured = "not_measured"
)

// Summary is what the table says: the photos measured and their leaves,
// and the photos not measured, by why.
type Summary struct {
	Path     string
	Measured int
	// Marked counts the measured photos drawn in Out's marked folder.
	Marked      int
	Leaves      int
	NotMeasured int
	// Why counts the photos not measured by their code.
	Why map[string]int
}

// TablePath is where a folder's table is.
func TablePath(root string) string {
	return filepath.Join(root, Out, TableName)
}

// WriteTable writes the table of a folder whole: a row a leaf of each
// photo measured, and a row for each photo or image not measured, with
// why, in the order of their paths. notSent says why photos without an
// outcome of their own were not sent in this run.
func WriteTable(check Check, record *Record, notSent []Left) (Summary, error) {
	summary := Summary{Path: TablePath(check.Root), Why: map[string]int{}}
	why := map[string]Left{}
	for _, left := range notSent {
		why[left.Rel] = left
	}
	type row struct {
		file   string
		leaf   int
		fields []string
	}
	var rows []row
	notMeasured := func(file, code, reason, analysis string) {
		summary.NotMeasured++
		summary.Why[code]++
		text := code
		if reason != "" {
			text += ": " + reason
		}
		rows = append(rows, row{file: file, fields: []string{file, "", "", "", "", "", statusNotMeasured, text, analysis}})
	}

	for _, photo := range check.Photos {
		entry := record.Photos[photo.Rel]
		if entry == nil || (!entry.Ended() && !entry.Running()) {
			if left, ok := why[photo.Rel]; ok {
				notMeasured(photo.Rel, left.Code, left.Reason, "")
			} else {
				notMeasured(photo.Rel, CodeNotSent, "not sent yet: run petiole measure again", "")
			}
			continue
		}
		switch entry.Status {
		case StatusSucceeded:
			switch {
			case entry.Leaves == nil && entry.ResultGone:
				notMeasured(photo.Rel, CodeResultGone, "the result is no longer kept: the API keeps one 30 days", entry.Analysis)
			case entry.Leaves == nil:
				notMeasured(photo.Rel, CodeResultUnread, "measured, and the result is still to be read: run petiole measure again", entry.Analysis)
			case len(*entry.Leaves) == 0:
				notMeasured(photo.Rel, CodeNoLeaf, "the analysis found no leaf", entry.Analysis)
			default:
				summary.Measured++
				if entry.Marked != "" {
					summary.Marked++
				}
				for _, leaf := range *entry.Leaves {
					summary.Leaves++
					rows = append(rows, row{file: photo.Rel, leaf: leaf.Leaf, fields: []string{
						photo.Rel, strconv.Itoa(leaf.Leaf), number(leaf.AreaCM2), number(leaf.PerimeterCM),
						number(leaf.ScalePxPerCM), number(leaf.Confidence), statusMeasured, "", entry.Analysis,
					}})
				}
			}
		case StatusCancelled, StatusRefused:
			notMeasured(photo.Rel, orCode(entry.Code, entry.Status), entry.Reason, entry.Analysis)
		case StatusSkipped:
			reason := "the photo was not run, and cost nothing; the next run sends it again"
			switch entry.Code {
			case CodeBatchStopped:
				reason = "the batch stopped, as more than half of its first photos could not be measured"
				if batch := record.Batches[entry.Batch]; batch != nil && batch.Reason != "" {
					reason += " (" + batch.Reason + ")"
				}
				reason += "; petiole measure --again sends it"
			case CodePhotoMissing:
				reason = "the photo did not reach the batch; the next run sends it again"
			case CodeBatchCancelled:
				reason = "the batch was cancelled; the next run sends it again"
			}
			notMeasured(photo.Rel, orCode(entry.Code, StatusSkipped), reason, entry.Analysis)
		case StatusUploading, StatusUploaded:
			notMeasured(photo.Rel, CodeNotStarted, "put in a batch that has not started: run petiole measure again", entry.Analysis)
		case StatusFailed:
			reason := entry.Reason
			if entry.Code != "" {
				reason = entry.Code + ", " + reason
			}
			notMeasured(photo.Rel, CodeFailed, reason+"; the next run sends it again", entry.Analysis)
		default:
			notMeasured(photo.Rel, CodeRunning, "still running when the run stopped: run petiole measure again", entry.Analysis)
		}
	}
	for _, left := range check.Left {
		notMeasured(left.Rel, left.Code, left.Reason, "")
	}

	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].file != rows[j].file {
			return rows[i].file < rows[j].file
		}
		return rows[i].leaf < rows[j].leaf
	})
	var data bytes.Buffer
	table := csv.NewWriter(&data)
	table.Write(columnNames())
	for _, row := range rows {
		table.Write(row.fields)
	}
	table.Flush()
	if err := table.Error(); err != nil {
		return summary, err
	}

	return summary, writeWhole(summary.Path, data.Bytes())
}

func number(value *float64) string {
	if value == nil {
		return ""
	}

	return strconv.FormatFloat(*value, 'f', -1, 64)
}

func orCode(code, otherwise string) string {
	if code != "" {
		return code
	}

	return otherwise
}
