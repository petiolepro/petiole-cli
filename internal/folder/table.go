package folder

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// TableName is the table of results, in a workflow's folder of results.
const TableName = "results.csv"

// A Column is one of the table's: its name, the unit of its values or the
// values it takes, and what it holds.
type Column struct {
	Name   string   `json:"name"`
	Unit   string   `json:"unit,omitempty"`
	Values []string `json:"values,omitempty"`
	About  string   `json:"about"`
}

// Columns are the leaf area's table's, in order: the folder runner's, so
// the same folder gives the same table whichever measured it. The header is written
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
	{Name: "algorithm", About: "the version of the workflow's measurement that measured the photo, or ended it without measuring it, as the API names it (algorithmVersion); empty where the record does not say, as for a photo measured by petiole 0.7.0 or earlier"},
}

// ObjectColumns are the columns of the table of any other workflow than
// the leaf area: the file, the object's type, then a column for each
// property the registry gives the workflow's object types that is a
// number, a boolean, a string or a list, under the registry's own name;
// then these, as the leaf area's table ends.
var ObjectColumns = struct{ Head, Tail []Column }{
	Head: []Column{
		{Name: "file", About: "the photo's path inside the folder, its folders joined by /"},
		{Name: "object", About: "the object's type, as the registry names it (GET /v1/object-types), such as photo; empty on the row of a photo not measured"},
	},
	Tail: []Column{
		{Name: "status", Values: []string{statusMeasured, statusNotMeasured}, About: "whether the row is an object measured or a photo not measured"},
		{Name: "reason", About: "on the row of a photo not measured, why: a code, then a colon and its words"},
		{Name: "analysis", About: "the id of the analysis that measured the photo; empty when none was made"},
		{Name: "algorithm", About: "the version of the workflow's measurement that measured the photo, or ended it without measuring it, as the API names it (algorithmVersion); empty where the record does not say, as for a photo measured by petiole 0.7.0 or earlier"},
	},
}

// columnNames is the leaf area's table's header.
func columnNames() []string {
	names := make([]string, len(Columns))
	for i, column := range Columns {
		names[i] = column.Name
	}

	return names
}

// ColourCorrection is the property of an object that says how its
// photo's colours were corrected, as a leaf of the greenness says it;
// NotCorrected is its value when they were not.
const (
	ColourCorrection = "color_correction"
	NotCorrected     = "none"
)

// The codes of a photo that is not measured, beside the API's and the
// check's.
const (
	CodeNotSent       = "not_sent"
	CodeRunning       = "still_running"
	CodeFailed        = "failed"
	CodeNoLeaf        = "no_leaf"
	CodeNoObject      = "no_object"
	CodeResultUnread  = "result_not_read"
	CodeResultGone    = "result_gone"
	CodeNotStarted    = "not_started"
	statusMeasured    = "measured"
	statusNotMeasured = "not_measured"
)

// Summary is what the table says: the photos measured and their leaves,
// or their objects, and the photos not measured, by why.
type Summary struct {
	Path     string
	Measured int
	// Marked counts the measured photos drawn in Out's marked folder.
	Marked int
	Leaves int
	// Objects counts the objects of the photos measured by their type, in
	// a table of objects; nil in the leaf area's.
	Objects map[string]int
	// Verdicts counts the objects that carry a verdict, by their type,
	// then their verdict.
	Verdicts map[string]map[string]int
	// NotCorrected counts the photos measured whose colours were not
	// corrected, as an object of theirs says.
	NotCorrected int
	NotMeasured  int
	// Why counts the photos not measured by their code.
	Why map[string]int
}

// TablePath is where a folder's table of a workflow is.
func TablePath(root, workflow string) string {
	return filepath.Join(ResultsDir(root, workflow), TableName)
}

// WriteTable writes the table of a folder's workflow whole: for the leaf
// area a row a leaf of each photo measured, and for any other workflow a
// row an object, its properties in columns, named; then a row for each
// photo or image not measured, with why, in the order of their paths.
// notSent says why photos without an outcome of their own were not sent
// in this run.
func WriteTable(check Check, record *Record, notSent []Left, columns []string) (Summary, error) {
	summary := Summary{Path: TablePath(check.Root, record.Of()), Why: map[string]int{}}
	header := columnNames()
	if !record.KeepsLeaves() {
		header = nil
		for _, column := range ObjectColumns.Head {
			header = append(header, column.Name)
		}
		header = append(header, columns...)
		for _, column := range ObjectColumns.Tail {
			header = append(header, column.Name)
		}
		summary.Objects, summary.Verdicts = map[string]int{}, map[string]map[string]int{}
	}
	why := map[string]Left{}
	for _, left := range notSent {
		why[left.Rel] = left
	}
	type row struct {
		file string
		// at is the row's place among its photo's.
		at     int
		fields []string
	}
	var rows []row
	notMeasured := func(file, code, reason, analysis, algorithm string) {
		summary.NotMeasured++
		summary.Why[code]++
		text := code
		if reason != "" {
			text += ": " + reason
		}
		fields := make([]string, len(header))
		fields[0] = file
		copy(fields[len(fields)-4:], []string{statusNotMeasured, text, analysis, algorithm})
		rows = append(rows, row{file: file, fields: fields})
	}
	// measured writes the rows of a photo whose result was read, and
	// says whether it had any.
	measured := func(rel string, entry *Entry) bool {
		if record.KeepsLeaves() {
			if entry.Leaves == nil {
				return false
			}
			for _, leaf := range *entry.Leaves {
				summary.Leaves++
				rows = append(rows, row{file: rel, at: leaf.Leaf, fields: []string{
					rel, strconv.Itoa(leaf.Leaf), number(leaf.AreaCM2), number(leaf.PerimeterCM),
					number(leaf.ScalePxPerCM), number(leaf.Confidence), statusMeasured, "", entry.Analysis, entry.AlgorithmVersion,
				}})
			}
			return len(*entry.Leaves) > 0
		}
		if entry.Objects == nil {
			return false
		}
		uncorrected := false
		for i, object := range *entry.Objects {
			if Text(object.Properties[ColourCorrection]) == NotCorrected {
				uncorrected = true
			}
			summary.Objects[object.Type]++
			if verdict := Text(object.Properties["verdict"]); verdict != "" {
				if summary.Verdicts[object.Type] == nil {
					summary.Verdicts[object.Type] = map[string]int{}
				}
				summary.Verdicts[object.Type][verdict]++
			}
			fields := []string{rel, object.Type}
			for _, name := range columns {
				fields = append(fields, Cell(object.Properties[name]))
			}
			rows = append(rows, row{file: rel, at: i + 1, fields: append(fields, statusMeasured, "", entry.Analysis, entry.AlgorithmVersion)})
		}
		if uncorrected && len(*entry.Objects) > 0 {
			summary.NotCorrected++
		}
		return len(*entry.Objects) > 0
	}

	for _, photo := range check.Photos {
		entry := record.Photos[photo.Rel]
		if entry == nil || (!entry.Ended() && !entry.Running()) {
			if left, ok := why[photo.Rel]; ok {
				notMeasured(photo.Rel, left.Code, left.Reason, "", "")
			} else {
				notMeasured(photo.Rel, CodeNotSent, "not sent yet: run petiole measure again", "", "")
			}
			continue
		}
		switch entry.Status {
		case StatusSucceeded:
			switch {
			case !entry.HasResult() && entry.ResultGone:
				notMeasured(photo.Rel, CodeResultGone, "the result is no longer kept: the API keeps one 30 days", entry.Analysis, entry.AlgorithmVersion)
			case !entry.HasResult():
				notMeasured(photo.Rel, CodeResultUnread, "measured, and the result is still to be read: run petiole measure again", entry.Analysis, entry.AlgorithmVersion)
			default:
				found := measured(photo.Rel, entry)
				switch {
				case found:
					summary.Measured++
					if entry.Marked != "" {
						summary.Marked++
					}
				case record.KeepsLeaves():
					notMeasured(photo.Rel, CodeNoLeaf, "the analysis found no leaf", entry.Analysis, entry.AlgorithmVersion)
				default:
					notMeasured(photo.Rel, CodeNoObject, "the analysis found nothing", entry.Analysis, entry.AlgorithmVersion)
				}
			}
		case StatusCancelled, StatusRefused:
			notMeasured(photo.Rel, orCode(entry.Code, entry.Status), entry.Reason, entry.Analysis, entry.AlgorithmVersion)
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
			notMeasured(photo.Rel, orCode(entry.Code, StatusSkipped), reason, entry.Analysis, entry.AlgorithmVersion)
		case StatusUploading, StatusUploaded:
			notMeasured(photo.Rel, CodeNotStarted, "put in a batch that has not started: run petiole measure again", entry.Analysis, entry.AlgorithmVersion)
		case StatusFailed:
			reason := entry.Reason
			if entry.Code != "" {
				reason = entry.Code + ", " + reason
			}
			notMeasured(photo.Rel, CodeFailed, reason+"; the next run sends it again", entry.Analysis, entry.AlgorithmVersion)
		default:
			notMeasured(photo.Rel, CodeRunning, "still running when the run stopped: run petiole measure again", entry.Analysis, entry.AlgorithmVersion)
		}
	}
	for _, left := range check.Left {
		notMeasured(left.Rel, left.Code, left.Reason, "", "")
	}

	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].file != rows[j].file {
			return rows[i].file < rows[j].file
		}
		return rows[i].at < rows[j].at
	})
	var data bytes.Buffer
	table := csv.NewWriter(&data)
	table.Write(header)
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

// Cell writes a property's value for a table: a number as it is, without
// an exponent; a string as it is; a list's items joined by ;. A missing
// value, or null, is empty; anything else, its JSON.
func Cell(raw json.RawMessage) string {
	var value any
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil {
		return ""
	}

	return cellOf(value, raw)
}

func cellOf(value any, raw json.RawMessage) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		items := make([]string, len(v))
		for i, item := range v {
			items[i] = cellOf(item, nil)
		}
		return strings.Join(items, ";")
	}
	if raw == nil {
		raw, _ = json.Marshal(value)
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil {
		return string(raw)
	}

	return compact.String()
}

// Text is a property's value when it is a string; "" otherwise.
func Text(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return ""
	}

	return text
}

// Texts are a property's values when it is a list of strings.
func Texts(raw json.RawMessage) []string {
	var texts []string
	json.Unmarshal(raw, &texts)

	return texts
}
