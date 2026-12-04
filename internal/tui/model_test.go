package tui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var escapes = regexp.MustCompile("\x1b\\[[0-9;]*m")

// visible is a line as it is seen, without its colours.
func visible(line string) string {
	return escapes.ReplaceAllString(line, "")
}

// fits checks a frame fits its terminal: no more lines than it has, each
// narrower than it, so it never scrolls nor wraps.
func fits(t *testing.T, lines []string, width, height int) {
	t.Helper()
	if len(lines) > height {
		t.Errorf("%d lines on a terminal of %d", len(lines), height)
	}
	for _, line := range lines {
		if n := utf8.RuneCountInString(visible(line)); n >= width {
			t.Errorf("a line of %d on a terminal of %d: %q", n, width, visible(line))
		}
	}
}

func frame(lines []string) string {
	var plain []string
	for _, line := range lines {
		plain = append(plain, visible(line))
	}
	return strings.Join(plain, "\n")
}

// aRun is a model of a run of n photos part way: some measured with
// their rows, some not, some under way.
func aRun(n int, color bool) (*Model, *time.Time) {
	now := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	var rels []string
	for i := range n {
		rels = append(rels, fmt.Sprintf("plot %d/IMG_%04d.jpg", i%3+1, i))
	}
	m := NewModel("leaf_area_v1", "/home/me/trial", []string{"100 photos to send · 2 other files", "Today, UTC: 12 of the 500 analyses a day made, 488 left"}, rels)
	m.Color = color
	m.Now = func() time.Time { return now }
	m.SetPhase(Going, "Sending 100 photos as analyses of leaf_area_v1, up to 8 at a time.")
	for i, rel := range rels {
		now = now.Add(time.Second)
		switch {
		case i < n/2:
			m.Set(rel, Measured, "2 leaves, 61.4 cm²")
			m.AddRows(Row{File: rel, Leaf: 1, Area: "30.20", Perimeter: "22.10", Scale: "201.33"}, Row{File: rel, Leaf: 2, Area: "31.20", Perimeter: "23.00", Scale: "201.33"})
		case i == n/2:
			m.Set(rel, NotMeasured, "The photo does not show the calibration pad (no_markers)")
			m.Problem(rel, "not measured: The photo does not show the calibration pad (no_markers)")
		case i < n/2+8:
			m.Set(rel, Running, "step 2 of 5")
		}
	}

	return m, &now
}

func TestAFrameFitsItsTerminalWhateverItsSize(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}, {60, 15}, {40, 11}, {200, 60}, {30, 5}, {10, 2}} {
		for _, n := range []int{1, 100, 2000} {
			for _, color := range []bool{false, true} {
				m, _ := aRun(n, color)
				fits(t, m.Render(size[0], size[1]), size[0], size[1])
				m.ToggleFailures()
				fits(t, m.Render(size[0], size[1]), size[0], size[1])
			}
		}
	}
}

func TestARunOf100IsSeenWhole(t *testing.T) {
	m, _ := aRun(100, false)

	view := frame(m.Render(100, 30))

	for _, want := range []string{
		"petiole  leaf_area_v1 · /home/me/trial",
		"100 photos to send · 2 other files",
		"50 measured  1 not measured  7 under way  42 waiting   1:40 · 31 a minute",
		"● measured  - not measured  × failed  ○ under way  · waiting",
		"Photos",
		"  ◦ plot 1/IMG_0051.jpg  running: step 2 of 5 (0:48)",
		"  - plot 3/IMG_0050.jpg  not measured: The photo does not show the calibration pad (no_markers)",
		"Table  the last",
		"  plot 2/IMG_0049.jpg     2      31.20         23.00       201.33",
		"Sending 100 photos as analyses of leaf_area_v1, up to 8 at a time.",
		"q stop   c cancel   f what was not measured   o open the folder of results",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("the view lacks %q", want)
		}
	}
	// Every photo has its mark, in the folder's order.
	lines := strings.Split(view, "\n")
	strip := lines[5] + lines[6]
	if strings.Count(strip, "●") != 50 || strings.Count(strip, "-") != 1 || strings.Count(strip, "◦") != 7 || strings.Count(strip, "·") != 42 {
		t.Errorf("the strip is %q", strip)
	}
	if t.Failed() {
		t.Log("\n" + view)
	}
}

func TestAFolderTooLargeForAMarkEachIsABar(t *testing.T) {
	m, _ := aRun(2000, false)

	view := frame(m.Render(80, 24))

	// Half measured, half waiting: a bar of 77, near half of each.
	bar := strings.Split(view, "\n")[5]
	measured, waiting := strings.Count(bar, "●"), strings.Count(bar, "·")
	if measured+waiting != 77 || measured < 37 || waiting < 37 {
		t.Fatalf("the bar is %q:\n%s", bar, view)
	}
}

func TestWhatWasNotMeasuredIsShownOnF(t *testing.T) {
	m, _ := aRun(100, false)
	for i := range 40 {
		m.Problem(fmt.Sprintf("x/IMG_%d.HEIC", i), "not sent: HEIC; leaf_area_v1 takes JPEG and PNG")
	}

	m.ToggleFailures()
	view := frame(m.Render(100, 30))

	for _, want := range []string{"Not measured  41 photos; f to go back", "  x/IMG_39.HEIC  not sent: HEIC; leaf_area_v1 takes JPEG and PNG", "more: the table has them all"} {
		if !strings.Contains(view, want) {
			t.Errorf("the list lacks %q:\n%s", want, view)
		}
	}
	m.ToggleFailures()
	if strings.Contains(frame(m.Render(100, 30)), "f to go back") {
		t.Fatal("f did not go back")
	}
}

func TestEachPhaseSaysItsKeys(t *testing.T) {
	m, now := aRun(10, false)
	for _, step := range []struct {
		phase Phase
		want  string
	}{
		{Ready, "Enter send   q leave"},
		{Going, "q stop   c cancel   f what was not measured"},
		{Stopping, "stopping: what was sent is kept"},
		{Done, "q leave   f what was not measured"},
	} {
		phase, want := step.phase, step.want
		m.SetPhase(phase, "the word")
		*now = now.Add(time.Minute)
		if view := frame(m.Render(80, 24)); !strings.Contains(view, want) || !strings.Contains(view, "the word") {
			t.Errorf("phase %d:\n%s", phase, view)
		}
	}
	// The clock stops at the end.
	end := frame(m.Render(80, 24))
	*now = now.Add(time.Hour)
	if frame(m.Render(80, 24)) != end {
		t.Fatal("the clock goes on after the run")
	}
}

func TestALongFolderShowsItsOwnName(t *testing.T) {
	m := NewModel("leaf_area_v1", "/home/someone/experiments/2026/greenhouse-b/trial-of-may", nil, []string{"a.jpg"})

	if top := frame(m.Render(60, 24)[:1]); top != "petiole  leaf_area_v1 · …nts/2026/greenhouse-b/trial-of-may" {
		t.Fatalf("the top line is %q", top)
	}
}

func TestColoursAreLeftOutWhenNotWanted(t *testing.T) {
	plain, _ := aRun(10, false)
	colored, _ := aRun(10, true)

	if strings.Contains(strings.Join(plain.Render(80, 24), ""), "\x1b[") {
		t.Fatal("colours where none are wanted")
	}
	if !strings.Contains(strings.Join(colored.Render(80, 24), ""), "\x1b[32m") {
		t.Fatal("no colour where it is wanted")
	}
}
