package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/credentials"
	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/run"
)

const (
	// Workflow is what a photo is run through: the leaf area.
	Workflow = "leaf_area_v1"
	// DefaultDailyLimit is an organisation's analyses a day on the
	// platform unless it was raised. A key cannot read its
	// organisation's.
	DefaultDailyLimit = 500
	// perMinute is the requests a minute a run keeps to, of the 60 an
	// organisation's keys and users share.
	perMinute = 50
)

// measure checks a folder's photos against what the workflow takes, then
// sends each as an analysis and follows it to its end, writing the table
// and the marked photos beside them. In a terminal it is the live view;
// with --plain, or when the output is no terminal, a line a photo.
func measure(ctx context.Context, args []string, env Env) int {
	set := flags(env, "measure", "measure [--dry-run] [--plain] [--limit n] [--daily-limit n] [folder or photo]")
	dryRun := set.Bool("dry-run", false, "check the folder and say what would be sent, and send nothing")
	plain := set.Bool("plain", false, "a line a photo, even in a terminal")
	limit := set.Int("limit", 0, "send at most this many photos in this run")
	dailyLimit := set.Int("daily-limit", DefaultDailyLimit, "the organisation's analyses a day, which a key cannot read")
	paths, ok := parseWithArgs(env, set, args, 1)
	if !ok {
		return ExitUsage
	}
	if *limit < 0 || *dailyLimit < 1 {
		fmt.Fprintln(env.Stderr, "petiole measure: --limit and --daily-limit are counts of photos.")
		return ExitUsage
	}
	path := "."
	if len(paths) == 1 {
		path = paths[0]
	}

	s, code := prepare(ctx, env, "petiole measure", path, *limit, *dailyLimit)
	if s == nil {
		return code
	}
	if env.Screen != nil && !*plain && !*dryRun && s.hasFiles() {
		return live(ctx, env, s, false)
	}
	s.printCheck()
	if *dryRun {
		fmt.Fprintf(env.Stdout, "Nothing was sent (--dry-run). %s.\n", strings.Replace(sendWords(len(s.plan.Send), len(s.plan.Follow)), "Sending", "A run would send", 1))
		return ExitOK
	}
	if !s.hasFiles() {
		fmt.Fprintf(env.Stdout, "No photo here to send to %s.\n", Workflow)
		return ExitFailed
	}

	return s.plainRun(ctx)
}

// plainRun runs the session a line a photo.
func (s *session) plainRun(ctx context.Context) int {
	env := s.env
	code := s.code()
	var result run.Result
	if s.work() == 0 {
		fmt.Fprintln(env.Stdout, "Nothing new to send.")
	} else {
		if err := s.start(); err != nil {
			fmt.Fprintln(env.Stderr, "petiole measure:", err)
			return ExitFailed
		}
		s.printStart()
		total := s.work()
		count := 0
		t := newTally()
		result = s.execute(ctx, func(event run.Event) {
			if words := t.take(event); words != "" {
				count++
				fmt.Fprintf(env.Stdout, "[%*d/%d]  %s  %s\n", len(fmt.Sprint(total)), count, total, event.Rel, words)
			}
		})
		code = max(code, summarise(env, s.base, s.record, result, t.counts))
	}

	summary, err := s.finish(result)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole measure:", err)
		return ExitFailed
	}
	printTable(env, summary)

	return code
}

// session is a folder made ready to measure: the key's client, the check,
// the record, and the plan, cut to the day's analyses and to --limit.
type session struct {
	env        Env
	base       string
	client     *api.Client
	options    run.Options
	takes      folder.Takes
	check      folder.Check
	record     *folder.Record
	plan       folder.Plan
	notSent    []folder.Left
	held       []folder.Left
	toSend     int
	byLimit    int
	byDay      int
	used       int
	usageErr   error
	dailyLimit int
	today      time.Time
}

// prepare does all that comes before the first photo is sent. What stops
// it is said on stderr, under name, and the session is then nil.
func prepare(ctx context.Context, env Env, name, path string, limit, dailyLimit int) (*session, int) {
	if _, err := os.Stat(path); err != nil {
		fmt.Fprintf(env.Stderr, "%s: no folder or photo at %s.\n", name, path)
		return nil, ExitUsage
	}
	base, account, err := origin(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return nil, ExitUsage
	}
	key, _, err := env.Store(account).Get()
	if errors.Is(err, credentials.ErrNoKey) {
		fmt.Fprintf(env.Stderr, "%s: not signed in. Run `petiole login` with a key from %s.\n", name, KeysPage)
		return nil, ExitFailed
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: the key kept on this computer could not be read: %v\n", name, err)
		return nil, ExitFailed
	}
	s := &session{env: env, base: base, client: env.Client(base, key), options: run.Defaults(Workflow), dailyLimit: dailyLimit}
	if env.Run != nil {
		s.options = env.Run(Workflow)
	} else {
		s.client.Pace = &api.Pacer{Every: time.Minute / perMinute, Burst: 10}
	}

	workflows, err := s.client.Workflows(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %s\n", name, explain(err, base))
		return nil, ExitFailed
	}
	var workflow *api.Workflow
	var ids []string
	for i := range workflows {
		ids = append(ids, workflows[i].ID)
		if workflows[i].ID == Workflow {
			workflow = &workflows[i]
		}
	}
	if workflow == nil {
		fmt.Fprintf(env.Stderr, "%s: this key may not use %s; it may use %s.\n", name, Workflow, orNothing(ids))
		return nil, ExitFailed
	}
	s.takes = folder.Takes{Workflow: Workflow, Types: workflow.Inputs.MimeTypes, MaxBytes: workflow.Inputs.MaxSizeBytes}

	where, _ := filepath.Abs(path)
	fmt.Fprintf(env.Stdout, "Checking %s for %s, which takes %s up to %s.\n", where, Workflow, typeList(s.takes.Types), folder.Size(s.takes.MaxBytes))
	if s.check, err = folder.Scan(path, s.takes); err != nil {
		fmt.Fprintf(env.Stderr, "%s: the folder could not be read: %v\n", name, err)
		return nil, ExitFailed
	}
	if s.record, err = folder.LoadRecord(s.check.Root); err != nil {
		fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return nil, ExitFailed
	}
	if (s.record.API != "" && s.record.API != base) || (s.record.Workflow != "" && s.record.Workflow != Workflow) {
		fmt.Fprintf(env.Stderr, "%s: %s records analyses of %s at %s, and this run is of %s at %s. Move it away to start afresh.\n",
			name, s.record.Path(), s.record.Workflow, s.record.API, Workflow, base)
		return nil, ExitFailed
	}
	s.plan = s.record.Plan(s.check)
	if ctx.Err() != nil {
		fmt.Fprintln(env.Stdout, "Stopped before anything was sent.")
		return nil, ExitFailed
	}

	// The day's analyses, as far as the key can see them: its own.
	s.today = time.Now().UTC()
	s.used, s.usageErr = usedOn(ctx, s.client, s.today)
	left := max(dailyLimit-s.used, 0)
	toSend := s.plan.Send
	s.toSend = len(toSend)
	if limit > 0 && len(toSend) > limit {
		s.byLimit = len(toSend) - limit
		for _, send := range toSend[limit:] {
			s.held = append(s.held, folder.Left{Rel: send.Rel, Code: folder.CodeNotSent, Reason: "waits for the next run, as --limit said"})
		}
		toSend = toSend[:limit]
	}
	if len(toSend) > left {
		s.byDay = len(toSend) - left
		for _, send := range toSend[left:] {
			s.held = append(s.held, folder.Left{Rel: send.Rel, Code: codeDailyLimit, Reason: "waits for the next day's analyses, after midnight UTC"})
		}
		toSend = toSend[:left]
	}
	s.plan.Send = toSend
	s.notSent = append(append([]folder.Left{}, s.check.Left...), s.plan.Unread...)

	return s, ExitOK
}

// hasFiles says the folder has a photo, or an image it would not send.
func (s *session) hasFiles() bool {
	return len(s.check.Photos) > 0 || len(s.check.Left) > 0
}

// work counts the photos the run sends, follows, or reads the result of.
func (s *session) work() int {
	return len(s.plan.Send) + len(s.plan.Follow) + len(s.plan.Collect)
}

// code is the exit code before the run: a photo held for the next day
// is one not measured.
func (s *session) code() int {
	if s.byDay > 0 {
		return ExitFailed
	}
	return ExitOK
}

// printCheck says the check, and the day's analyses.
func (s *session) printCheck() {
	env := s.env
	printCheck(env, s.check, s.plan, s.notSent, s.toSend)
	switch {
	case s.usageErr != nil:
		fmt.Fprintf(env.Stdout, "This key's analyses of today could not be read (%s); counting none.\n", explain(s.usageErr, s.base))
	default:
		fmt.Fprintf(env.Stdout, "Today, UTC, this key has made %d of the %d analyses a day it may make%s, so %d are left.\n",
			s.used, s.dailyLimit, defaultNote(s.dailyLimit), max(s.dailyLimit-s.used, 0))
	}
	if s.byLimit > 0 {
		fmt.Fprintf(env.Stdout, "%d %s for the next run, as --limit says.\n", s.byLimit, plural(s.byLimit, "photo waits", "photos wait"))
	}
	if s.byDay > 0 {
		fmt.Fprintf(env.Stdout, "%d %s for a run after midnight UTC, in %s: the day's analyses are used up.%s\n",
			s.byDay, plural(s.byDay, "photo waits", "photos wait"), untilMidnight(s.today), raiseNote(s.dailyLimit))
	}
}

// printStart says what the run is about to do.
func (s *session) printStart() {
	if n := len(s.plan.Send) + len(s.plan.Follow); n > 0 {
		fmt.Fprintf(s.env.Stdout, "%s, up to %d at a time.\n", sendWords(len(s.plan.Send), len(s.plan.Follow)), s.options.AtOnce)
	}
	if n := len(s.plan.Collect); n > 0 {
		fmt.Fprintf(s.env.Stdout, "Reading the results of %d %s measured before.\n", n, plural(n, "photo", "photos"))
	}
}

// start writes the record before the first photo is sent, so a folder
// that cannot take it is found before anything is.
func (s *session) start() error {
	s.record.API, s.record.Workflow = s.base, Workflow
	if err := s.record.Save(); err != nil {
		return fmt.Errorf("what is sent could not be recorded in %s: %v", filepath.Dir(s.record.Path()), reasonOf(err))
	}
	return nil
}

func (s *session) execute(ctx context.Context, report func(run.Event)) run.Result {
	return run.Run(ctx, s.client, s.record, s.plan, s.options, report)
}

// finish writes the table, whole, of every photo of the folder as it
// stands after the run.
func (s *session) finish(result run.Result) (folder.Summary, error) {
	why := append(append(append([]folder.Left{}, s.notSent...), result.NotSent...), s.held...)
	for _, rel := range result.Unsent {
		if result.Quota != nil {
			why = append(why, folder.Left{Rel: rel, Code: "quota_exceeded", Reason: "the day's analyses were used up; run petiole measure again after midnight UTC"})
		} else {
			why = append(why, folder.Left{Rel: rel, Code: folder.CodeNotSent, Reason: "the run stopped before it was sent; run petiole measure again"})
		}
	}
	summary, err := folder.WriteTable(s.check, s.record, why)
	if err != nil {
		return summary, fmt.Errorf("the table could not be written to %s: %v", summary.Path, reasonOf(err))
	}
	return summary, nil
}

func printTable(env Env, summary folder.Summary) {
	if summary.Marked > 0 {
		fmt.Fprintf(env.Stdout, "The leaves are drawn on the photos in %s.\n", filepath.Join(filepath.Dir(summary.Path), "marked"))
	}
	fmt.Fprintln(env.Stdout, tableWords(summary))
}

// tally counts a run's photos by how they ended, and says each in words.
type tally struct {
	counts map[string]int
}

func newTally() *tally {
	return &tally{counts: map[string]int{}}
}

// take counts an event and says its photo's line; "" for an event that
// has none.
func (t *tally) take(event run.Event) string {
	switch event.Kind {
	case run.Ended:
		// A measured photo has its line once its result is read.
		if event.Entry.Status != folder.StatusSucceeded {
			t.counts[event.Entry.Status]++
			return endWords(event.Entry)
		}
	case run.Measured:
		t.counts[folder.StatusSucceeded]++
		if event.Reason != "" && !event.Entry.ResultGone {
			t.counts["unread"]++
		}
		return measuredWords(event)
	case run.Refused:
		t.counts[folder.StatusRefused]++
		return "refused by the API: " + codeAndReason(event.Entry.Code, event.Entry.Reason)
	case run.NotSent:
		t.counts["notSent"]++
		return "not sent: " + event.Reason
	}

	return ""
}

// codeDailyLimit: a photo that waits for the next day's analyses.
const codeDailyLimit = "daily_limit"

// measuredWords says how a measured photo's result was read.
func measuredWords(event run.Event) string {
	switch {
	case event.Reason != "":
		return "measured; " + event.Reason
	case event.Entry.Leaves == nil:
		return "measured"
	}
	leaves := len(*event.Entry.Leaves)
	if leaves == 0 {
		return "measured, and no leaf was found"
	}
	what := fmt.Sprintf("measured: %d %s", leaves, plural(leaves, "leaf", "leaves"))
	total, known := 0.0, false
	for _, leaf := range *event.Entry.Leaves {
		if leaf.AreaCM2 != nil {
			total += *leaf.AreaCM2
			known = true
		}
	}
	if known {
		what += fmt.Sprintf(", %s cm²", strconv.FormatFloat(total, 'f', 1, 64))
	}
	if event.Entry.Note != "" {
		what += "; " + event.Entry.Note
	}

	return what
}

// tableWords is the run's last line: the table, how many photos were
// measured, how many not, and why.
func tableWords(summary folder.Summary) string {
	text := fmt.Sprintf("%s: %d %s measured, %d %s", summary.Path, summary.Measured, plural(summary.Measured, "photo", "photos"),
		summary.Leaves, plural(summary.Leaves, "leaf", "leaves"))
	if summary.NotMeasured == 0 {
		return text + "."
	}
	codes := make([]string, 0, len(summary.Why))
	for code := range summary.Why {
		codes = append(codes, code)
	}
	sort.Slice(codes, func(i, j int) bool {
		if summary.Why[codes[i]] != summary.Why[codes[j]] {
			return summary.Why[codes[i]] > summary.Why[codes[j]]
		}
		return codes[i] < codes[j]
	})
	var why []string
	for _, code := range codes {
		why = append(why, fmt.Sprintf("%d %s", summary.Why[code], code))
	}

	return fmt.Sprintf("%s; %d not measured: %s.", text, summary.NotMeasured, strings.Join(why, ", "))
}

// parseWithArgs parses a command's flags, which may come before and after
// its arguments, and takes at most most arguments.
func parseWithArgs(env Env, set *flag.FlagSet, args []string, most int) ([]string, bool) {
	var positional []string
	for {
		if err := set.Parse(args); err != nil {
			return nil, false
		}
		if set.NArg() == 0 {
			break
		}
		positional = append(positional, set.Arg(0))
		args = set.Args()[1:]
	}
	if len(positional) > most {
		fmt.Fprintf(env.Stderr, "petiole %s: %q is not expected.\n", set.Name(), positional[most])
		set.Usage()
		return nil, false
	}

	return positional, true
}

// usedOn is how many of the key's analyses ended on day, UTC, whatever
// their workflow: the daily quota counts them all.
func usedOn(ctx context.Context, client *api.Client, day time.Time) (int, error) {
	date := day.Format(time.DateOnly)
	usage, err := client.Usage(ctx, date, date)
	if err != nil {
		return 0, err
	}
	used := 0
	for _, d := range usage.Days {
		used += d.Ended()
	}

	return used, nil
}

func printCheck(env Env, check folder.Check, plan folder.Plan, notSent []folder.Left, toSend int) {
	rows := tabwriter.NewWriter(env.Stdout, 0, 4, 2, ' ', tabwriter.AlignRight)
	row := func(count int, what string) {
		if count > 0 {
			fmt.Fprintf(rows, "\t%d\t  %s\n", count, what)
		}
	}
	row(toSend, plural(toSend, "photo", "photos")+" to send")
	row(plan.Measured, "measured before")
	row(plan.NotMeasured, "not measured before, and not sent again: the same photo would end the same way")
	row(len(plan.Follow), "still running from an earlier run: followed, not sent again")
	row(check.Others, plural(check.Others, "other file, which is no image", "other files, which are no images")+": left alone")
	row(len(notSent), "not sent:")
	rows.Flush()
	if len(notSent) > 0 {
		list := tabwriter.NewWriter(env.Stdout, 0, 4, 2, ' ', 0)
		for _, left := range notSent {
			fmt.Fprintf(list, "          %s\t%s\n", left.Rel, left.Reason)
		}
		list.Flush()
	}
}

func sendWords(send, follow int) string {
	switch {
	case send > 0 && follow > 0:
		return fmt.Sprintf("Sending %d %s as analyses of %s, and following %d of an earlier run", send, plural(send, "photo", "photos"), Workflow, follow)
	case send > 0:
		return fmt.Sprintf("Sending %d %s as analyses of %s", send, plural(send, "photo", "photos"), Workflow)
	case follow > 0:
		return fmt.Sprintf("Following %d %s of an earlier run", follow, plural(follow, "analysis", "analyses"))
	}

	return "Nothing to send"
}

func endWords(entry folder.Entry) string {
	switch entry.Status {
	case folder.StatusSucceeded:
		return "measured"
	case folder.StatusCancelled:
		return "not measured: " + codeAndReason(entry.Code, entry.Reason)
	}

	return "failed: " + codeAndReason(entry.Code, entry.Reason) + "; the next run sends it again"
}

// codeAndReason says why, in the API's words, with its code to look up:
// "The photo does not show the pad (no_markers)".
func codeAndReason(code, reason string) string {
	reason = strings.TrimSuffix(strings.TrimSpace(reason), ".")
	switch {
	case code == "":
		return reason
	case reason == "":
		return code
	}

	return reason + " (" + code + ")"
}

// summarise says how the run ended, and returns its exit code.
func summarise(env Env, base string, record *folder.Record, result run.Result, counts map[string]int) int {
	var parts []string
	for _, part := range []struct {
		key, words string
	}{
		{folder.StatusSucceeded, "measured"},
		{folder.StatusCancelled, "not measured"},
		{folder.StatusFailed, "failed"},
		{folder.StatusRefused, "refused"},
		{"notSent", "not sent"},
	} {
		if counts[part.key] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[part.key], part.words))
		}
	}
	head := "Done"
	if result.Err != nil || result.Quota != nil {
		head = "So far"
	}
	if len(parts) == 0 {
		parts = []string{"none has ended"}
	}
	fmt.Fprintf(env.Stdout, "%s: %d sent; %s.\n", head, result.Sent, strings.Join(parts, ", "))

	unsent, running := len(result.Unsent), len(result.Running)
	switch {
	case result.Quota != nil:
		fmt.Fprintf(env.Stdout, "The day's analyses are used up: %s %d %s not sent; run again after midnight UTC, in %s.\n",
			result.Quota.Detail, unsent, plural(unsent, "photo was", "photos were"), untilMidnight(time.Now().UTC()))
	case errors.Is(result.Err, context.Canceled):
		fmt.Fprintln(env.Stdout, "Stopped.")
	case result.Err != nil:
		var apiErr *api.Error
		if errors.As(result.Err, &apiErr) {
			fmt.Fprintln(env.Stderr, "petiole measure:", explain(result.Err, base))
		} else {
			fmt.Fprintln(env.Stderr, "petiole measure:", result.Err)
		}
	}
	if running > 0 || unsent > 0 {
		var what []string
		if running > 0 {
			what = append(what, fmt.Sprintf("%d %s on the platform", running, plural(running, "analysis goes on running", "analyses go on running")))
		}
		if unsent > 0 && result.Quota == nil {
			what = append(what, fmt.Sprintf("%d %s not sent", unsent, plural(unsent, "photo was", "photos were")))
		}
		if len(what) > 0 {
			fmt.Fprintf(env.Stdout, "%s: run `petiole measure` again to follow and send the rest.\n", capitalise(strings.Join(what, ", and ")))
		}
	}
	if counts[folder.StatusFailed] > 0 || counts["notSent"] > 0 {
		fmt.Fprintln(env.Stdout, "The next run sends again the photos that failed or were not sent.")
	}
	if counts["unread"] > 0 {
		fmt.Fprintf(env.Stdout, "The next run reads the %d %s not read now.\n", counts["unread"], plural(counts["unread"], "result", "results"))
	}
	fmt.Fprintf(env.Stdout, "What was sent is recorded in %s, so the next run sends only what is new.\n", record.Path())

	if result.Err != nil || result.Quota != nil || unsent > 0 || running > 0 ||
		counts[folder.StatusFailed] > 0 || counts["notSent"] > 0 || counts["unread"] > 0 {
		return ExitFailed
	}

	return ExitOK
}

func untilMidnight(now time.Time) string {
	now = now.UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	left := midnight.Sub(now).Round(time.Minute)
	hours, minutes := int(left.Hours()), int(left.Minutes())%60
	if hours == 0 {
		return fmt.Sprintf("%d min", minutes)
	}

	return fmt.Sprintf("%d h %d min", hours, minutes)
}

func defaultNote(limit int) string {
	if limit == DefaultDailyLimit {
		return " (the platform's default)"
	}

	return ""
}

func raiseNote(limit int) string {
	if limit == DefaultDailyLimit {
		return fmt.Sprintf(" If your organisation may make more than %d a day, say how many with --daily-limit.", DefaultDailyLimit)
	}

	return ""
}

func typeList(kinds []string) string {
	upper := make([]string, len(kinds))
	for i, kind := range kinds {
		upper[i] = strings.ToUpper(strings.TrimPrefix(kind, "image/"))
	}
	switch len(upper) {
	case 0:
		return "nothing"
	case 1:
		return upper[0]
	}

	return strings.Join(upper[:len(upper)-1], ", ") + " and " + upper[len(upper)-1]
}

func orNothing(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}

	return strings.Join(ids, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

func capitalise(text string) string {
	if text == "" {
		return text
	}

	return strings.ToUpper(text[:1]) + text[1:]
}

func reasonOf(err error) string {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err.Error()
	}

	return err.Error()
}
