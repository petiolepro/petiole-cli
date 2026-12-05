package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/tui"
)

// fakeScreen is a terminal of a fixed size: it keeps every frame drawn,
// and gives the keys a test presses.
type fakeScreen struct {
	t             *testing.T
	width, height int
	keys          chan tui.Key

	mu      sync.Mutex
	frames  [][]string
	started bool
	stopped bool
}

func newFakeScreen(t *testing.T, width, height int) *fakeScreen {
	return &fakeScreen{t: t, width: width, height: height, keys: make(chan tui.Key, 8)}
}

func (s *fakeScreen) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = true
	return nil
}

func (s *fakeScreen) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
}

func (s *fakeScreen) Size() (int, int) { return s.width, s.height }

func (s *fakeScreen) Draw(lines []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, append([]string{}, lines...))
}

func (s *fakeScreen) Keys() <-chan tui.Key { return s.keys }

func (s *fakeScreen) press(key tui.Key) { s.keys <- key }

var colours = regexp.MustCompile("\x1b\\[[0-9;]*m")

func (s *fakeScreen) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.frames) == 0 {
		return ""
	}
	return colours.ReplaceAllString(strings.Join(s.frames[len(s.frames)-1], "\n"), "")
}

// waitFor waits for a frame that says text, and returns it.
func (s *fakeScreen) waitFor(text string) string {
	s.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if frame := s.last(); strings.Contains(frame, text) {
			return frame
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.t.Fatalf("no frame says %q; the last is:\n%s", text, s.last())
	return ""
}

// fitted checks every frame drawn fitted the screen: the run was seen
// whole, without scrolling.
func (s *fakeScreen) fitted() {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, frame := range s.frames {
		if len(frame) > s.height {
			s.t.Fatalf("a frame of %d lines on a screen of %d", len(frame), s.height)
		}
		for _, line := range frame {
			if n := utf8.RuneCountInString(colours.ReplaceAllString(line, "")); n >= s.width {
				s.t.Fatalf("a line of %d on a screen of %d: %q", n, s.width, line)
			}
		}
	}
}

// The ticket's done when: a run of 100 photos is followed from start to
// end without scrolling, from petiole alone, which sends nothing until
// Enter.
func TestARunOf100IsFollowedLiveFromStartToEnd(t *testing.T) {
	b := newBench(t)
	for i := range 100 {
		b.photo(fmt.Sprintf("plot %d/IMG_%04d.jpg", i%4+1, i), "")
	}
	b.photo("plot 1/no-pad.jpg", "cancel")
	b.screen = newFakeScreen(t, 100, 30)
	exit := make(chan int)

	go func() { exit <- b.command(context.Background()) }()

	b.screen.waitFor("Enter sends 101 photos in 1 batch of leaf_area.")
	time.Sleep(50 * time.Millisecond)
	if b.api.madeFor() != nil && len(b.api.madeFor()) != 0 {
		t.Fatal("a photo was sent before Enter")
	}
	b.screen.press(tui.KeyEnter)
	b.screen.waitFor("Table  the last")
	done := b.screen.waitFor("Done. " + filepath.Join("Petiole", "results.csv") + ": 100 photos measured, 100 leaves; 1 not measured: 1 no_markers.")
	for _, want := range []string{"100 measured  1 not measured", "q leave   f what was not measured"} {
		if !strings.Contains(done, want) {
			t.Errorf("the last frame lacks %q:\n%s", want, done)
		}
	}
	b.screen.press('f')
	b.screen.waitFor("plot 1/no-pad.jpg  not measured: Why: no_markers (no_markers)")
	b.screen.press('o')
	b.screen.waitFor("Opened Petiole.")
	b.screen.press('q')

	if code := <-exit; code != ExitOK {
		t.Fatalf("exit %d:\n%s", code, b.output())
	}
	b.screen.fitted()
	if !b.screen.started || !b.screen.stopped {
		t.Fatal("the terminal was not taken and given back")
	}
	if len(b.opened) != 1 || b.opened[0] != filepath.Join(b.record().Root(), "Petiole") {
		t.Fatalf("opened %v", b.opened)
	}
	// The run in plain lines, once the terminal is given back.
	for _, want := range []string{"101  to send", "Done       101 sent: 100 measured, 1 not measured", "results.csv\n           100 photos measured, 100 leaves\n           1 not measured: 1 no_markers\n"} {
		if !strings.Contains(b.stdout.String(), want) {
			t.Errorf("the lines lack %q:\n%s", want, b.stdout.String())
		}
	}
}

// The ticket's done when: stopping a run keeps what was measured.
func TestStoppingTheRunKeepsWhatWasMeasured(t *testing.T) {
	b := newBench(t)
	for i := range 60 {
		b.photo(fmt.Sprintf("IMG_%04d.jpg", i), "")
	}
	b.api.do(func(f *fakeAPI) { f.pauseAfter = 20 })
	b.screen = newFakeScreen(t, 80, 24)
	exit := make(chan int)

	// petiole measure in a terminal starts at once.
	go func() { exit <- b.measure(context.Background()) }()

	b.screen.waitFor("20 measured")
	b.screen.press('q')
	code := <-exit
	if last := b.screen.last(); !strings.Contains(last, "Stopped. "+filepath.Join("Petiole", "results.csv")+": 20 photos measured") {
		t.Fatalf("the last frame is:\n%s", last)
	}

	if code != ExitAgain {
		t.Fatalf("exit %d:\n%s", code, b.output())
	}
	b.screen.fitted()
	measured := 0
	for _, entry := range b.record().Photos {
		if entry.Status == folder.StatusSucceeded && entry.Leaves != nil {
			measured++
		}
	}
	if measured != 20 {
		t.Fatalf("%d photos are kept measured", measured)
	}
	table, _ := os.ReadFile(filepath.Join(b.dir, "Petiole", "results.csv"))
	if got := strings.Count(string(table), ",measured,"); got != 20 {
		t.Fatalf("the table has %d rows measured:\n%s", got, table)
	}
	for _, want := range []string{"Stopped.", "go on running on the platform", "results.csv\n           20 photos measured, 20 leaves\n           40 not measured"} {
		if !strings.Contains(b.stdout.String(), want) {
			t.Errorf("the lines lack %q:\n%s", want, b.stdout.String())
		}
	}

	// The next run follows what was running, and sends the rest.
	b.api.do(func(f *fakeAPI) { f.paused, f.pauseAfter = false, 0 })
	b.screen = nil
	b.measureCode = b.measure(context.Background())
	b.expect(ExitOK, "results.csv\n           60 photos measured, 60 leaves\n")
	for file, count := range b.api.madeFor() {
		if count != 1 {
			t.Errorf("%s was made %d analyses of", file, count)
		}
	}
}

func TestLeavingBeforeEnterSendsNothing(t *testing.T) {
	b := newBench(t)
	b.photo("IMG_1.jpg", "")
	b.screen = newFakeScreen(t, 80, 24)
	exit := make(chan int)

	go func() { exit <- b.command(context.Background()) }()
	b.screen.waitFor("Enter sends 1 photo")
	b.screen.press('q')

	if code := <-exit; code != ExitOK || !strings.Contains(b.stdout.String(), "Nothing was sent.") {
		t.Fatalf("exit %d:\n%s", code, b.output())
	}
	if b.api.posts != 0 {
		t.Fatal("a photo was sent")
	}
	if _, err := os.Stat(filepath.Join(b.dir, "Petiole")); err == nil {
		t.Fatal("the folder of results was made")
	}
}

func TestPetioleAloneIsTheUsageWithoutATerminalOrAKey(t *testing.T) {
	b := newBench(t)
	b.photo("IMG_1.jpg", "")

	if code := b.command(context.Background()); code != ExitOK || !strings.Contains(b.stdout.String(), "Usage:") {
		t.Fatalf("without a terminal: exit %d\n%s", code, b.output())
	}
	b.screen = newFakeScreen(t, 80, 24)
	b.noKey = true
	if code := b.command(context.Background()); code != ExitOK || !strings.Contains(b.stdout.String(), "Usage:") || b.screen.started {
		t.Fatalf("without a key: exit %d\n%s", code, b.output())
	}
	b.noKey = false
	b.screen.started = false
	if code := b.measure(context.Background(), "--plain"); code != ExitOK || !strings.Contains(b.stdout.String(), "  IMG_1.jpg       1      10.0") || b.screen.started {
		t.Fatalf("--plain: exit %d\n%s", code, b.output())
	}
}
