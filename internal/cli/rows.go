package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// A run in plain lines is three blocks: what it is about to do, a line a
// label; its photos, a line each, their figures in columns; and how it
// ended, a line a label again. A thing is said once, and a path as it is
// reached from where the command runs.

// labelWidth is the width of the labels that begin a run's lines:
// "Corrected", the longest.
const labelWidth = 9

// row writes a line under its label: "Folder     /home/me/photos". With
// no label, the line goes on under the one before.
func row(w io.Writer, label, text string) {
	if label == "" {
		fmt.Fprintf(w, "%*s%s\n", labelWidth+2, "", text)
		return
	}
	fmt.Fprintf(w, "%-*s  %s\n", labelWidth, label, text)
}

// counted is a count and what it counts.
type counted struct {
	n    int
	what string
}

// countRows writes counts under a label, a line each, the counts aligned
// to the right, and returns the column their words begin at. A count of
// none has no line.
func countRows(w io.Writer, label string, rows []counted) int {
	rows = slices.DeleteFunc(slices.Clone(rows), func(c counted) bool { return c.n == 0 })
	width := 0
	for _, c := range rows {
		width = max(width, len(thousands(c.n)))
	}
	for i, c := range rows {
		if i > 0 {
			label = ""
		}
		row(w, label, fmt.Sprintf("%*s  %s", width, thousands(c.n), c.what))
	}

	return labelWidth + 2 + width + 2
}

// listRows writes names and what is said of each, in two columns, each
// line beginning at the column indent.
func listRows(w io.Writer, indent int, rows [][2]string) {
	width := 0
	for _, r := range rows {
		width = max(width, utf8.RuneCountInString(r[0]))
	}
	for _, r := range rows {
		fmt.Fprintf(w, "%*s%-*s  %s\n", indent, "", width, r[0], r[1])
	}
}

// near is a path as it is reached from where the command runs: inside
// the current folder, from it; anywhere else, whole.
func near(path string) string {
	here, err := os.Getwd()
	if err != nil {
		return path
	}
	rel, err := filepath.Rel(here, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}

	return rel
}

// maxFileWidth bounds the column of the photos' names: a longer name
// pushes its own line out, not every line.
const maxFileWidth = 48

// leafFigures are a measured photo's leaves in figures: how many, their
// area together, and their greenness when they carry it.
type leafFigures struct {
	leaves int
	// area is in cm², to one place; "" when no leaf has one.
	area string
	// dgci is one value or the least to the most; "" without greenness.
	dgci string
	// uncorrected says the leaves' colours were not corrected by the
	// pad's, and note what went wrong with a result that was read.
	uncorrected bool
	note        string
}

// figuresOf are the figures of leaves by their areas and their greenness.
func figuresOf(areas []*float64, greenness []float64) *leafFigures {
	f := &leafFigures{leaves: len(areas)}
	total, known := 0.0, false
	for _, area := range areas {
		if area != nil {
			total, known = total+*area, true
		}
	}
	if known {
		f.area = strconv.FormatFloat(total, 'f', 1, 64)
	}
	if len(greenness) > 0 {
		f.dgci = dgciWords(greenness)
	}

	return f
}

// words say the figures in a line of their own, as the live view does:
// "2 leaves, 60.0 cm², DGCI 0.48 to 0.61".
func (f leafFigures) words() string {
	words := fmt.Sprintf("%d %s", f.leaves, plural(f.leaves, "leaf", "leaves"))
	if f.area != "" {
		words += ", " + f.area + " cm²"
	}
	if f.dgci != "" {
		words += ", DGCI " + f.dgci
	}
	if notes := f.notes(); notes != "" {
		words += " (" + notes + ")"
	}

	return words
}

func (f leafFigures) notes() string {
	var notes []string
	if f.uncorrected {
		notes = append(notes, "colours not corrected")
	}
	if f.note != "" {
		notes = append(notes, f.note)
	}

	return strings.Join(notes, "; ")
}

// The columns of the photos' figures, under photoRows' header.
const (
	leavesHead = "leaves"
	areaHead   = "area cm²"
	dgciHead   = "DGCI"
)

// cells say the figures under the header's columns.
func (f leafFigures) cells(dgci bool) string {
	cells := fmt.Sprintf("%*d  %*s", len(leavesHead), f.leaves, utf8.RuneCountInString(areaHead), f.area)
	if dgci {
		cells += fmt.Sprintf("  %-*s", len(dgciHead), f.dgci)
	}
	if notes := f.notes(); notes != "" {
		cells += "  " + notes
	}

	return strings.TrimRight(cells, " ")
}

// photoRows writes a run's photos, a line each as it ends: its name,
// then its leaves' figures under a header that names them and their
// units once, or what became of it in words.
type photoRows struct {
	w     io.Writer
	width int
	// figures says the workflow measures leaves, so the lines have the
	// header; dgci, that the leaves carry their greenness.
	figures, dgci bool
	begun         bool
}

// photoRows are the lines of the photos the session's run touches.
func (s *session) photoRows() *photoRows {
	p := &photoRows{w: s.env.Stdout}
	for _, rel := range s.rels() {
		p.width = max(p.width, utf8.RuneCountInString(rel))
	}
	p.width = min(p.width, maxFileWidth)
	if s.mode == nil {
		leaves := slices.Contains(s.workflow.ObjectTypes, api.LeafObject)
		p.dgci = leaves && slices.Contains(s.registry.Columns([]string{api.LeafObject}), api.LeafDGCI)
		p.figures = s.workflow.ID == folder.LeafArea || p.dgci || (leaves && len(s.workflow.ObjectTypes) == 1)
	}

	return p
}

// write writes a photo's line: its figures when it has them and the
// lines have their header, else words.
func (p *photoRows) write(rel, words string, figures *leafFigures) {
	if !p.begun {
		p.begun = true
		fmt.Fprintln(p.w)
		if p.figures {
			head := fmt.Sprintf("  %-*s  %s  %s", p.width, "", leavesHead, areaHead)
			if p.dgci {
				head += "  " + dgciHead
			}
			fmt.Fprintln(p.w, head)
		}
	}
	if figures != nil && p.figures {
		words = figures.cells(p.dgci)
	}
	fmt.Fprintf(p.w, "  %-*s  %s\n", p.width, rel, words)
}
