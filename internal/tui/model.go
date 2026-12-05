// Package tui is the live view of a run in a terminal: what is to be
// sent, each photo's state as it goes, the totals, and the table's rows
// as they arrive. The view is a model drawn as lines of text, so it is
// tested without a terminal; Terminal draws it on a real one.
package tui

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// State is where a photo is.
type State int

const (
	Waiting State = iota
	Sending
	Queued
	Running
	// Reading: measured, and its result being read.
	Reading
	Measured
	NotMeasured
	Failed
	NotSent
)

var stateWords = map[State]string{
	Waiting: "waiting", Sending: "sending", Queued: "queued", Running: "running", Reading: "reading the result",
	Measured: "measured", NotMeasured: "not measured", Failed: "failed", NotSent: "not sent",
}

func (s State) inFlight() bool { return s >= Sending && s <= Reading }
func (s State) ended() bool    { return s >= Measured }

// Phase is where the run is.
type Phase int

const (
	// Ready: the check is shown, and nothing is sent until Enter.
	Ready Phase = iota
	Going
	Stopping
	Done
)

// Row is a row of the table, as it arrived.
type Row struct {
	File      string
	Leaf      int
	Area      string
	Perimeter string
	Scale     string
}

type photo struct {
	rel    string
	state  State
	detail string
	since  time.Time
}

type problem struct {
	rel, what string
}

// Model is the view's state. Its methods may be called from any
// goroutine.
type Model struct {
	mu       sync.Mutex
	title    string
	folder   string
	check    []string
	photos   []*photo
	byRel    map[string]*photo
	rows     []Row
	problems []problem
	phase    Phase
	message  string
	started  time.Time
	ended    time.Time
	failures bool
	// Color says the lines may carry the terminal's colours.
	Color bool
	// Good and Bad name the two ends of a photo that the view counts and
	// marks: "measured" and "not measured" when they are empty; a check's
	// are "ready" and "not ready".
	Good, Bad string
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// maxRows bounds the table's rows kept for the view.
const maxRows = 500

// NewModel is the view of a run of the photos rels of folder, under
// title, whose check says check.
func NewModel(title, folder string, check []string, rels []string) *Model {
	m := &Model{title: title, folder: folder, check: check, byRel: map[string]*photo{}}
	sorted := append([]string{}, rels...)
	sort.Strings(sorted)
	for _, rel := range sorted {
		if m.byRel[rel] != nil {
			continue
		}
		p := &photo{rel: rel}
		m.photos = append(m.photos, p)
		m.byRel[rel] = p
	}

	return m
}

// good and bad are the words of a photo's two ends.
func (m *Model) good() string {
	if m.Good != "" {
		return m.Good
	}
	return stateWords[Measured]
}

func (m *Model) bad() string {
	if m.Bad != "" {
		return m.Bad
	}
	return stateWords[NotMeasured]
}

func (m *Model) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Set says where a photo is, and what of it.
func (m *Model) Set(rel string, state State, detail string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.byRel[rel]
	if p == nil {
		p = &photo{rel: rel}
		m.photos = append(m.photos, p)
		m.byRel[rel] = p
	}
	if p.state != state {
		p.since = m.now()
	}
	p.state, p.detail = state, detail
}

// Problem says why a photo was not measured, for the list of what failed.
func (m *Model) Problem(rel, what string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.problems = append(m.problems, problem{rel: rel, what: what})
}

// AddRows adds rows of the table, as they arrive.
func (m *Model) AddRows(rows ...Row) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = append(m.rows, rows...)
	if len(m.rows) > maxRows {
		m.rows = m.rows[len(m.rows)-maxRows:]
	}
}

// SetPhase moves the run on, with a word to show.
func (m *Model) SetPhase(phase Phase, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if phase == Going && m.started.IsZero() {
		m.started = m.now()
	}
	if phase == Done && m.ended.IsZero() {
		m.ended = m.now()
	}
	m.phase, m.message = phase, message
}

// Phase is where the run is.
func (m *Model) Phase() Phase {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.phase
}

// Say shows a word, in the same phase.
func (m *Model) Say(message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.message = message
}

// ToggleFailures shows what was not measured in place of the photos and
// the table, or back.
func (m *Model) ToggleFailures() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failures = !m.failures
}

// Render draws the view as lines, at most height of them, each narrower
// than width, so the terminal never scrolls.
func (m *Model) Render(width, height int) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := &drawing{width: width - 1, color: m.Color}
	if d.width < 20 || height < 3 {
		return []string{d.line(seg{text: "petiole: the window is too small"})}
	}

	counts := map[State]int{}
	for _, p := range m.photos {
		counts[p.state]++
	}
	totals := m.totals(counts)
	footer := m.footer(d)
	// The folder is cut from its start, so its own name shows.
	heading := "  " + m.title + " · "
	where := cutStart(m.folder, d.width-utf8.RuneCountInString("petiole"+heading))
	if height < 12 {
		lines := []string{d.line(seg{text: "petiole", style: bold}, seg{text: heading + where}), d.line(totals...)}
		return append(lines, footer...)[:min(height, 2+len(footer))]
	}

	lines := []string{d.line(seg{text: "petiole", style: bold}, seg{text: heading + where, style: dim})}
	for _, text := range m.check {
		lines = append(lines, d.line(seg{text: text}))
	}
	lines = append(lines, "", d.line(totals...))
	lines = append(lines, m.strip(d, height)...)
	lines = append(lines, "")

	room := height - len(lines) - len(footer)
	if room > 0 {
		var body []string
		if m.failures {
			body = m.failureList(d, room)
		} else {
			photosRoom := room
			tableRoom := 0
			if len(m.rows) > 0 && room >= 8 {
				tableRoom = room / 2
				photosRoom = room - tableRoom
			}
			body = append(m.photoList(d, photosRoom), m.table(d, tableRoom)...)
		}
		for len(body) < room {
			body = append(body, "")
		}
		lines = append(lines, body[:room]...)
	}
	lines = append(lines, footer...)
	if len(lines) > height {
		lines = lines[:height]
	}

	return lines
}

// totals says how many photos are where, how long the run has taken, and
// at what pace.
func (m *Model) totals(counts map[State]int) []seg {
	var segs []seg
	add := func(n int, words string, style string) {
		if n > 0 {
			if len(segs) > 0 {
				segs = append(segs, seg{text: "  "})
			}
			segs = append(segs, seg{text: fmt.Sprintf("%d %s", n, words), style: style})
		}
	}
	add(counts[Measured], m.good(), green)
	add(counts[NotMeasured], m.bad(), yellow)
	add(counts[Failed]+counts[NotSent], "failed or not sent", red)
	add(counts[Sending]+counts[Queued]+counts[Running]+counts[Reading], "under way", cyan)
	add(counts[Waiting], "waiting", dim)
	if len(segs) == 0 {
		segs = append(segs, seg{text: "No photo to send", style: dim})
	}
	if !m.started.IsZero() {
		end := m.now()
		if !m.ended.IsZero() {
			end = m.ended
		}
		took := end.Sub(m.started)
		text := "   " + clock(took)
		ended := counts[Measured] + counts[NotMeasured] + counts[Failed]
		if took > 20*time.Second && ended > 0 {
			text += fmt.Sprintf(" · %.0f a minute", float64(ended)/took.Minutes())
		}
		segs = append(segs, seg{text: text, style: dim})
	}

	return segs
}

func clock(d time.Duration) string {
	seconds := int(d.Round(time.Second).Seconds())
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// stripRows bounds the lines of the strip, a mark a photo; a folder
// larger than they hold is a bar.
const stripRows = 4

var marks = map[State]seg{
	Waiting: {text: "·", style: dim}, Sending: {text: "↑", style: cyan}, Queued: {text: "○", style: cyan},
	Running: {text: "◦", style: cyan}, Reading: {text: "○", style: cyan}, Measured: {text: "●", style: green},
	NotMeasured: {text: "-", style: yellow}, Failed: {text: "×", style: red}, NotSent: {text: "×", style: red},
}

// strip is every photo, a mark each in the folder's order, under its
// legend; or, for a folder too large, a bar of the same.
func (m *Model) strip(d *drawing, height int) []string {
	if len(m.photos) == 0 {
		return nil
	}
	legend := d.line(seg{text: "● " + m.good() + "  - " + m.bad() + "  × failed  ○ under way  · waiting", style: dim})
	perLine := max(10, d.width-2)
	rows := (len(m.photos) + perLine - 1) / perLine
	if rows <= stripRows && height >= 20 {
		var lines []string
		for row := range rows {
			segs := []seg{{text: "  "}}
			for _, p := range m.photos[row*perLine : min(len(m.photos), (row+1)*perLine)] {
				segs = append(segs, marks[p.state])
			}
			lines = append(lines, d.line(segs...))
		}
		return append(lines, legend)
	}

	// A bar: each state its share of the width.
	order := []State{Measured, NotMeasured, Failed, NotSent, Reading, Running, Queued, Sending, Waiting}
	counts := map[State]int{}
	for _, p := range m.photos {
		counts[p.state]++
	}
	segs := []seg{{text: "  "}}
	width := perLine
	used := 0
	for i, state := range order {
		n := counts[state] * width / len(m.photos)
		if i == len(order)-1 {
			n = width - used
		}
		used += n
		mark := marks[state]
		mark.text = strings.Repeat(mark.text, n)
		segs = append(segs, mark)
	}

	return []string{d.line(segs...), legend}
}

// photoList is the photos under way, the oldest first, then those that
// ended last, the latest first: a line a photo, as many as there is room
// for.
func (m *Model) photoList(d *drawing, room int) []string {
	if room <= 0 {
		return nil
	}
	var going, ended []*photo
	for _, p := range m.photos {
		switch {
		case p.state.inFlight():
			going = append(going, p)
		case p.state.ended():
			ended = append(ended, p)
		}
	}
	sort.SliceStable(going, func(i, j int) bool { return going[i].since.Before(going[j].since) })
	sort.SliceStable(ended, func(i, j int) bool { return ended[i].since.After(ended[j].since) })
	shown := append(going, ended...)
	if len(shown) == 0 {
		return []string{d.line(seg{text: "Photos", style: bold}), d.line(seg{text: "  none under way yet", style: dim})}
	}
	nameWidth := 0
	for _, p := range shown[:min(len(shown), room-1)] {
		nameWidth = max(nameWidth, utf8.RuneCountInString(p.rel))
	}
	nameWidth = min(nameWidth, d.width/2)
	lines := []string{d.line(seg{text: "Photos", style: bold})}
	now := m.now()
	if !m.ended.IsZero() {
		now = m.ended
	}
	for _, p := range shown {
		if len(lines) >= room {
			break
		}
		// A photo that ended, measured or not, says what was found: its
		// mark says which.
		words := stateWords[p.state]
		switch {
		case p.detail == "":
			if p.state == Measured || p.state == NotMeasured {
				words = map[State]string{Measured: m.good(), NotMeasured: m.bad()}[p.state]
			}
		case p.state == Measured || p.state == NotMeasured:
			words = p.detail
		default:
			words += ": " + p.detail
		}
		if p.state.inFlight() && !p.since.IsZero() {
			words += fmt.Sprintf(" (%s)", clock(now.Sub(p.since)))
		}
		mark := marks[p.state]
		lines = append(lines, d.line(seg{text: "  "}, mark, seg{text: " " + pad(cut(p.rel, nameWidth), nameWidth) + "  "}, seg{text: words, style: mark.style}))
	}

	return lines
}

// table is the table's last rows, as they arrived.
func (m *Model) table(d *drawing, room int) []string {
	if room < 3 || len(m.rows) == 0 {
		return nil
	}
	fileWidth := 4
	shown := m.rows[max(0, len(m.rows)-(room-2)):]
	for _, row := range shown {
		fileWidth = max(fileWidth, utf8.RuneCountInString(row.File))
	}
	fileWidth = min(fileWidth, d.width/2)
	cell := func(file, leaf, area, perimeter, scale string) string {
		return "  " + pad(cut(file, fileWidth), fileWidth) + "  " + padLeft(leaf, 4) + "  " + padLeft(area, 9) + "  " + padLeft(perimeter, 12) + "  " + padLeft(scale, 11)
	}
	lines := []string{
		d.line(seg{text: "Table", style: bold}, seg{text: fmt.Sprintf("  the last %d %s of results.csv", len(shown), plural(len(shown), "row", "rows")), style: dim}),
		d.line(seg{text: cell("file", "leaf", "area cm²", "perimeter cm", "scale px/cm"), style: dim}),
	}
	for _, row := range shown {
		lines = append(lines, d.line(seg{text: cell(row.File, fmt.Sprint(row.Leaf), row.Area, row.Perimeter, row.Scale)}))
	}

	return lines
}

// failureList is what was not measured, and why, the latest first.
func (m *Model) failureList(d *drawing, room int) []string {
	lines := []string{d.line(seg{text: strings.ToUpper(m.bad()[:1]) + m.bad()[1:], style: bold}, seg{text: fmt.Sprintf("  %d %s; f to go back", len(m.problems), plural(len(m.problems), "photo", "photos")), style: dim})}
	if len(m.problems) == 0 {
		return append(lines, d.line(seg{text: "  none so far", style: dim}))
	}
	fit := room - 1
	shown := len(m.problems)
	if shown > fit {
		shown = fit - 1
	}
	for i := len(m.problems) - 1; i >= len(m.problems)-shown; i-- {
		p := m.problems[i]
		lines = append(lines, d.line(seg{text: "  " + p.rel, style: bold}, seg{text: "  " + p.what}))
	}
	if more := len(m.problems) - shown; more > 0 {
		lines = append(lines, d.line(seg{text: fmt.Sprintf("  and %d more: the table has them all", more), style: dim}))
	}

	return lines
}

// footer is the word of the moment, and the keys.
func (m *Model) footer(d *drawing) []string {
	failures := "f what was " + m.bad()
	if m.Bad != "" {
		failures = "f what is " + m.bad()
	}
	keys := map[Phase]string{
		Ready:    "Enter send   q leave",
		Going:    "q stop   c cancel   " + failures + "   o open the folder of results",
		Stopping: "stopping: what was sent is kept",
		Done:     "q leave   " + failures + "   o open the folder of results",
	}[m.phase]

	// The word of the moment goes on to a second line sooner than it is
	// cut.
	var lines []string
	for _, text := range wrap(m.message, d.width, 2) {
		lines = append(lines, d.line(seg{text: text, style: bold}))
	}

	return append(lines, d.line(seg{text: keys, style: dim}))
}

// The styles of a segment.
const (
	bold   = "1"
	dim    = "2"
	red    = "31"
	green  = "32"
	yellow = "33"
	cyan   = "36"
)

type seg struct {
	text  string
	style string
}

type drawing struct {
	width int
	color bool
}

// line joins segments into a line no wider than the drawing, cut with an
// ellipsis, in colour when the terminal takes it.
func (d *drawing) line(segs ...seg) string {
	var b strings.Builder
	left := d.width
	for _, s := range segs {
		if left <= 0 {
			break
		}
		text := s.text
		if n := utf8.RuneCountInString(text); n > left {
			text = cut(text, left)
		}
		left -= utf8.RuneCountInString(text)
		if d.color && s.style != "" && text != "" {
			b.WriteString("\x1b[" + s.style + "m" + text + "\x1b[0m")
		} else {
			b.WriteString(text)
		}
	}

	return b.String()
}

// wrap breaks text at its spaces into at most most lines no wider than
// width; what is left over stays on the last, for line to cut.
func wrap(text string, width, most int) []string {
	lines := []string{}
	for len(lines) < most-1 && utf8.RuneCountInString(text) > width {
		runes := []rune(text)
		at := strings.LastIndex(string(runes[:width+1]), " ")
		if at <= 0 {
			break
		}
		lines = append(lines, text[:at])
		text = text[at+1:]
	}

	return append(lines, text)
}

// cut shortens text to n runes, its last an ellipsis.
func cut(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	if n <= 1 {
		return strings.Repeat("…", max(n, 0))
	}
	runes := []rune(text)

	return string(runes[:n-1]) + "…"
}

// cutStart shortens text to n runes from its start, its first an
// ellipsis.
func cutStart(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	if n <= 1 {
		return strings.Repeat("…", max(n, 0))
	}

	return "…" + string(runes[len(runes)-n+1:])
}

func pad(text string, n int) string {
	return text + strings.Repeat(" ", max(0, n-utf8.RuneCountInString(text)))
}

func padLeft(text string, n int) string {
	return strings.Repeat(" ", max(0, n-utf8.RuneCountInString(text))) + text
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
