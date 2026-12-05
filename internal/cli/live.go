package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/run"
	"github.com/petiolepro/petiole-cli/internal/tui"
)

// frameEvery is how often the live view is drawn.
const frameEvery = 150 * time.Millisecond

// live is the live view of a session: the check, then the run as it goes,
// a mark and a line a photo, the totals and the table's rows as they
// arrive. q stops following the run, c twice cancels it on the platform,
// f shows what was not measured, o opens the folder of results. Interactive, as `petiole` alone is, it sends nothing
// until Enter, and stays when the run is done until q; otherwise it
// starts at once and leaves at the end. Either way it says the run in
// plain lines once the terminal is given back.
func live(ctx context.Context, env Env, s *session, interactive bool) int {
	title := folder.Name(s.workflow.ID)
	if s.mode != nil {
		title = s.mode.title(s)
	}
	model := tui.NewModel(title, s.check.Root, s.checkSummary(), s.rels())
	model.Color = env.Getenv(EnvNoColor) == ""
	if s.mode != nil {
		model.Good, model.Bad = s.mode.ends()
	}
	for _, follow := range s.plan.Follow {
		model.Set(follow.Rel, tui.Queued, "sent by an earlier run")
	}
	for _, batch := range s.plan.Batches {
		for _, send := range batch.Photos {
			model.Set(send.Rel, tui.Queued, "in batch "+batch.ID)
		}
	}
	for _, collect := range s.plan.Collect {
		model.Set(collect.Rel, tui.Waiting, "measured before; its result is to be read")
	}
	for _, left := range s.notSent {
		model.Problem(left.Rel, "not sent: "+left.Reason)
	}
	screen := env.Screen
	if err := screen.Start(); err != nil {
		s.printCheck()
		return s.plainRun(ctx)
	}
	// Whatever happens, the terminal is given back as it was.
	defer screen.Stop()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// c asks to cancel the run's batches, and c again does: the run then
	// sends nothing more and follows them until they are cancelled.
	cancelRun := make(chan struct{})
	s.options.Cancel = cancelRun
	cancelAsked, cancelling := false, false
	results := make(chan run.Result, 1)
	t := newTally(s.registry, s.mode)
	var result run.Result
	var summary folder.Summary
	var finishErr error
	// executed: the run began; wrote: the table was written; stopping:
	// a stop was asked for, and the view leaves once the run has.
	executed, wrote, stopping := false, false, false

	finish := func() {
		wrote = true
		summary, finishErr = s.finish(result)
		model.SetPhase(tui.Done, s.doneWords(result, summary, finishErr, executed))
	}
	begin := func() {
		if s.work() == 0 {
			finish()
			return
		}
		if err := s.start(); err != nil {
			finishErr = err
			model.SetPhase(tui.Done, "petiole: "+err.Error())
			return
		}
		executed = true
		model.SetPhase(tui.Going, s.startWords()+s.paceWords()+".")
		go func() {
			results <- s.execute(runCtx, func(event run.Event) { show(model, t, event) })
		}()
	}
	if interactive {
		model.SetPhase(tui.Ready, s.readyWords())
	} else {
		begin()
	}

	// quit stops the run, or leaves the view when none goes; it says
	// whether to leave now.
	quit := func() bool {
		if model.Phase() != tui.Going {
			return model.Phase() != tui.Stopping
		}
		stopping = true
		cancel()
		model.SetPhase(tui.Stopping, "Stopping. What has started goes on running on the platform, and a batch not started waits; the next run follows both.")
		return false
	}
	ticker := time.NewTicker(frameEvery)
	defer ticker.Stop()
	keys, interrupted := screen.Keys(), ctx.Done()
	for leave := false; !leave; {
		width, height := screen.Size()
		screen.Draw(model.Render(width, height))
		select {
		case <-ticker.C:
		case <-interrupted:
			interrupted = nil
			leave = quit()
		case result = <-results:
			finish()
			leave = !interactive || stopping
			if leave {
				screen.Draw(model.Render(screen.Size()))
			}
		case key, ok := <-keys:
			if key != 'c' && key != 'C' {
				cancelAsked = false
			}
			switch {
			case !ok:
				keys = nil
				leave = quit()
			case key == 'q' || key == 'Q' || key == tui.KeyInterrupt || key == tui.KeyEscape:
				leave = quit()
			case key == tui.KeyEnter && model.Phase() == tui.Ready:
				begin()
			case (key == 'c' || key == 'C') && model.Phase() == tui.Going && !cancelling:
				if !cancelAsked {
					cancelAsked = true
					model.Say("c again cancels this run's batches on the platform: the photos not yet run are not run, at no cost. q only stops following them.")
					break
				}
				cancelling = true
				close(cancelRun)
				model.Say("Cancelling: nothing more is sent, and the batches end once their photos under way have.")
			case key == 'f' || key == 'F':
				model.ToggleFailures()
			case key == 'o' || key == 'O':
				model.Say(s.open(env))
			}
		}
	}
	screen.Stop()

	// The run in plain lines, on the terminal's own screen.
	s.printCheck()
	switch {
	case finishErr != nil:
		fmt.Fprintf(env.Stderr, "%s: %v\n", s.words().command, finishErr)
		return ExitFailed
	case !wrote:
		fmt.Fprintln(env.Stdout, "Nothing was sent.")
		return ExitOK
	}
	code := s.code()
	if executed {
		code = worse(code, summarise(env, s.base, s.record, result, t.counts, false, s.words()))
	} else {
		row(env.Stdout, "Sending", nothingNew)
	}

	return worse(code, s.printEnd(summary))
}

// show puts a run's event on the view, and counts it.
func show(model *tui.Model, t *tally, event run.Event) {
	if words := batchLine(event); words != "" {
		model.Say("Batch " + strings.Replace(words, "  ", " ", 1))
		return
	}
	words := t.take(event)
	rel := event.Rel
	switch event.Kind {
	case run.Sending:
		model.Set(rel, tui.Sending, "")
	case run.Sent:
		detail := ""
		if event.Entry.Batch != "" {
			detail = "uploaded to its batch"
		}
		model.Set(rel, tui.Queued, detail)
	case run.Changed:
		state := tui.Queued
		if event.Entry.Status == folder.StatusStarted || event.Entry.Status == folder.StatusRunning {
			state = tui.Running
		}
		model.Set(rel, state, event.Step)
	case run.Ended:
		switch event.Entry.Status {
		case folder.StatusSucceeded:
			model.Set(rel, tui.Reading, "")
		case folder.StatusCancelled:
			model.Set(rel, tui.NotMeasured, codeAndReason(event.Entry.Code, event.Entry.Reason))
			model.Problem(rel, words)
		case folder.StatusSkipped:
			model.Set(rel, tui.NotSent, strings.TrimPrefix(words, "not run"))
			model.Problem(rel, words)
		default:
			model.Set(rel, tui.Failed, codeAndReason(event.Entry.Code, event.Entry.Reason))
			model.Problem(rel, words)
		}
	case run.Measured:
		// The mark says the photo is measured: the line, what was found.
		detail := words
		switch {
		case event.Reason != "":
			detail = event.Reason
		case words == "measured":
			detail = ""
		}
		if t.mode != nil && event.Reason == "" && event.Entry.Objects != nil && len(*event.Entry.Objects) > 0 {
			if _, ok := t.mode.line(*event.Entry.Objects); ok {
				model.Set(rel, tui.Measured, words)
			} else {
				model.Set(rel, tui.NotMeasured, words)
				model.Problem(rel, words)
			}
			break
		}
		switch {
		case event.Reason != "":
			model.Set(rel, tui.Measured, detail)
			model.Problem(rel, words)
		case event.Entry.Leaves != nil && len(*event.Entry.Leaves) == 0:
			model.Set(rel, tui.NotMeasured, detail)
			model.Problem(rel, "not measured: no leaf was found")
		case event.Entry.Objects != nil && len(*event.Entry.Objects) == 0:
			model.Set(rel, tui.NotMeasured, detail)
			model.Problem(rel, "not measured: nothing was found")
		case event.Entry.Objects != nil:
			model.Set(rel, tui.Measured, detail)
		default:
			model.Set(rel, tui.Measured, detail)
		}
		if event.Entry.Leaves != nil {
			for _, leaf := range *event.Entry.Leaves {
				model.AddRows(tui.Row{File: rel, Leaf: leaf.Leaf, Area: short(leaf.AreaCM2), Perimeter: short(leaf.PerimeterCM), Scale: short(leaf.ScalePxPerCM)})
			}
		}
	case run.Refused:
		model.Set(rel, tui.NotMeasured, "refused by the API")
		model.Problem(rel, words)
	case run.NotSent:
		model.Set(rel, tui.NotSent, event.Reason)
		model.Problem(rel, words)
	}
}

func short(value *float64) string {
	if value == nil {
		return ""
	}
	return fmt.Sprintf("%.2f", *value)
}

// rels are the photos the run will touch: those to send, to follow, and
// to read the result of.
func (s *session) rels() []string {
	var rels []string
	for _, send := range s.plan.Send {
		rels = append(rels, send.Rel)
	}
	for _, follow := range s.plan.Follow {
		rels = append(rels, follow.Rel)
	}
	for _, batch := range s.plan.Batches {
		for _, send := range batch.Photos {
			rels = append(rels, send.Rel)
		}
	}
	for _, collect := range s.plan.Collect {
		rels = append(rels, collect.Rel)
	}
	return rels
}

// checkSummary is the check in two lines, for the view.
func (s *session) checkSummary() []string {
	var parts []string
	add := func(n int, words string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, words))
		}
	}
	add(s.toSend, plural(s.toSend, "photo", "photos")+" to send")
	add(s.plan.Measured, s.words().done+" before")
	add(s.plan.NotMeasured, s.words().notDone+" before")
	add(s.following(), "still under way from before")
	add(s.plan.Stopped, "not run by a batch's stop (--again)")
	add(len(s.notSent), "not sent (f says why)")
	add(s.check.Others, plural(s.check.Others, "other file", "other files"))
	if len(parts) == 0 {
		parts = []string{"No photo to send"}
	}
	lines := []string{strings.Join(parts, " · ")}

	today := fmt.Sprintf("Today, UTC: %d of the %d analyses a day made, %d left", s.used, s.dailyLimit, max(s.dailyLimit-s.used, 0))
	if s.batches {
		today = fmt.Sprintf("Today, UTC: %d analyses made, of the %s batch photos a day, %s left", s.used, thousands(s.dailyLimit), thousands(max(s.dailyLimit-s.used, 0)))
	}
	if s.usageErr != nil {
		today = "Today's analyses could not be read; counting none"
	}
	if s.byDay > 0 {
		today += fmt.Sprintf(" · %d %s for the next day", s.byDay, plural(s.byDay, "waits", "wait"))
	}
	if s.byLimit > 0 {
		today += fmt.Sprintf(" · %d %s for the next run (--limit)", s.byLimit, plural(s.byLimit, "waits", "wait"))
	}

	return append(lines, today)
}

func (s *session) readyWords() string {
	if s.work() == 0 {
		return "Nothing new to send. Enter writes the table again."
	}
	words := strings.Replace(s.startWords(), "Sending", "Enter sends", 1)
	if len(s.plan.Send)+s.following() == 0 {
		words = fmt.Sprintf("Enter reads the results of %d %s measured before", len(s.plan.Collect), plural(len(s.plan.Collect), "photo", "photos"))
	}
	return strings.Replace(words, "Following", "Enter follows", 1) + "."
}

// doneWords says how the run ended, in a line.
func (s *session) doneWords(result run.Result, summary folder.Summary, err error, executed bool) string {
	if err != nil {
		return "petiole: " + err.Error()
	}
	table := strings.Replace(tableWords(summary, s.registry), summary.Path, near(summary.Path), 1)
	if s.mode != nil {
		table = s.mode.doneWords(s, summary)
	}
	switch {
	case result.Quota != nil:
		return "The day's analyses are used up. " + table
	case errors.Is(result.Err, context.Canceled):
		return "Stopped. " + table
	case len(result.Cancelled) > 0:
		return "Cancelled: the photos not run cost nothing, and the next run sends them. " + table
	case result.Err != nil:
		return "Stopped: " + strings.TrimSuffix(stopWords(result.Err, s.base), ".") + ". " + table
	case !executed:
		return "Nothing new to send. " + table
	}
	return "Done. " + table
}

// open opens the folder of the workflow's results, and says so, the
// folder as it is reached from where the command runs.
func (s *session) open(env Env) string {
	dir := s.record.ResultsDir()
	if _, err := os.Stat(dir); err != nil {
		return "Nothing is written yet: the folder of results comes with the first photo sent."
	}
	if env.Open == nil {
		return "The folder of results is " + near(dir) + "."
	}
	if err := env.Open(dir); err != nil {
		return "The folder of results, " + near(dir) + ", could not be opened: " + err.Error()
	}
	return "Opened " + near(dir) + "."
}

// OpenFolder opens a folder in the system's file manager.
func OpenFolder(dir string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", dir)
	case "windows":
		command = exec.Command("explorer", dir)
	default:
		command = exec.Command("xdg-open", dir)
	}
	if err := command.Start(); err != nil {
		return err
	}
	go command.Wait()

	return nil
}
