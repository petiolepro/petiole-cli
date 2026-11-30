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
// sends each as an analysis and follows it to its end, recording what was
// sent beside the photos so the next run sends only what is new.
func measure(ctx context.Context, args []string, env Env) int {
	set := flags(env, "measure", "measure [--dry-run] [--limit n] [--daily-limit n] [folder or photo]")
	dryRun := set.Bool("dry-run", false, "check the folder and say what would be sent, and send nothing")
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
	if _, err := os.Stat(path); err != nil {
		fmt.Fprintf(env.Stderr, "petiole measure: no folder or photo at %s.\n", path)
		return ExitUsage
	}

	base, account, err := origin(env)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole measure:", err)
		return ExitUsage
	}
	key, _, err := env.Store(account).Get()
	if errors.Is(err, credentials.ErrNoKey) {
		fmt.Fprintln(env.Stderr, "petiole measure: not signed in. Run `petiole login` with a key from "+KeysPage+".")
		return ExitFailed
	}
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole measure: the key kept on this computer could not be read:", err)
		return ExitFailed
	}
	client := env.Client(base, key)
	options := run.Defaults(Workflow)
	if env.Run != nil {
		options = env.Run(Workflow)
	} else {
		client.Pace = &api.Pacer{Every: time.Minute / perMinute, Burst: 10}
	}

	workflows, err := client.Workflows(ctx)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole measure:", explain(err, base))
		return ExitFailed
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
		fmt.Fprintf(env.Stderr, "petiole measure: this key may not use %s; it may use %s.\n", Workflow, orNothing(ids))
		return ExitFailed
	}
	takes := folder.Takes{Workflow: Workflow, Types: workflow.Inputs.MimeTypes, MaxBytes: workflow.Inputs.MaxSizeBytes}

	where, _ := filepath.Abs(path)
	fmt.Fprintf(env.Stdout, "Checking %s for %s, which takes %s up to %s.\n", where, Workflow, typeList(takes.Types), folder.Size(takes.MaxBytes))
	check, err := folder.Scan(path, takes)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole measure: the folder could not be read:", err)
		return ExitFailed
	}
	record, err := folder.LoadRecord(check.Root)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole measure:", err)
		return ExitFailed
	}
	if (record.API != "" && record.API != base) || (record.Workflow != "" && record.Workflow != Workflow) {
		fmt.Fprintf(env.Stderr, "petiole measure: %s records analyses of %s at %s, and this run is of %s at %s. Move it away to start afresh.\n",
			record.Path(), record.Workflow, record.API, Workflow, base)
		return ExitFailed
	}
	plan := record.Plan(check)
	if ctx.Err() != nil {
		fmt.Fprintln(env.Stdout, "Stopped before anything was sent.")
		return ExitFailed
	}

	// The day's analyses, as far as the key can see them: its own.
	today := time.Now().UTC()
	used, usageErr := usedOn(ctx, client, today)
	left := max(*dailyLimit-used, 0)

	toSend := plan.Send
	var held []folder.Left
	heldByLimit, heldByDay := 0, 0
	if *limit > 0 && len(toSend) > *limit {
		heldByLimit = len(toSend) - *limit
		for _, send := range toSend[*limit:] {
			held = append(held, folder.Left{Rel: send.Rel, Code: folder.CodeNotSent, Reason: "waits for the next run, as --limit said"})
		}
		toSend = toSend[:*limit]
	}
	if len(toSend) > left {
		heldByDay = len(toSend) - left
		for _, send := range toSend[left:] {
			held = append(held, folder.Left{Rel: send.Rel, Code: codeDailyLimit, Reason: "waits for the next day's analyses, after midnight UTC"})
		}
		toSend = toSend[:left]
	}
	plan.Send = toSend

	notSent := append(append([]folder.Left{}, check.Left...), plan.Unread...)
	printCheck(env, check, plan, notSent, heldByLimit+heldByDay+len(toSend))
	switch {
	case usageErr != nil:
		fmt.Fprintf(env.Stdout, "This key's analyses of today could not be read (%s); counting none.\n", explain(usageErr, base))
	default:
		fmt.Fprintf(env.Stdout, "Today, UTC, this key has made %d of the %d analyses a day it may make%s, so %d are left.\n",
			used, *dailyLimit, defaultNote(*dailyLimit), left)
	}
	if heldByLimit > 0 {
		fmt.Fprintf(env.Stdout, "%d %s for the next run, as --limit says.\n", heldByLimit, plural(heldByLimit, "photo waits", "photos wait"))
	}
	if heldByDay > 0 {
		fmt.Fprintf(env.Stdout, "%d %s for a run after midnight UTC, in %s: the day's analyses are used up.%s\n",
			heldByDay, plural(heldByDay, "photo waits", "photos wait"), untilMidnight(today), raiseNote(*dailyLimit))
	}

	if *dryRun {
		fmt.Fprintf(env.Stdout, "Nothing was sent (--dry-run). %s.\n", strings.Replace(sendWords(len(toSend), len(plan.Follow)), "Sending", "A run would send", 1))
		return ExitOK
	}
	if len(check.Photos) == 0 && len(check.Left) == 0 {
		fmt.Fprintf(env.Stdout, "No photo here to send to %s.\n", Workflow)
		return ExitFailed
	}

	code := ExitOK
	if heldByDay > 0 {
		code = ExitFailed
	}
	var result run.Result
	if len(toSend)+len(plan.Follow)+len(plan.Collect) == 0 {
		fmt.Fprintln(env.Stdout, "Nothing new to send.")
	} else {
		record.API, record.Workflow = base, Workflow
		if err := record.Save(); err != nil {
			fmt.Fprintf(env.Stderr, "petiole measure: what is sent could not be recorded in %s: %v\n", filepath.Dir(record.Path()), reasonOf(err))
			return ExitFailed
		}
		if len(toSend)+len(plan.Follow) > 0 {
			fmt.Fprintf(env.Stdout, "%s, up to %d at a time.\n", sendWords(len(toSend), len(plan.Follow)), options.AtOnce)
		}
		if len(plan.Collect) > 0 {
			fmt.Fprintf(env.Stdout, "Reading the results of %d %s measured before.\n", len(plan.Collect), plural(len(plan.Collect), "photo", "photos"))
		}

		total := len(toSend) + len(plan.Follow) + len(plan.Collect)
		count := 0
		counts := map[string]int{}
		line := func(rel, what string) {
			count++
			fmt.Fprintf(env.Stdout, "[%*d/%d]  %s  %s\n", len(fmt.Sprint(total)), count, total, rel, what)
		}
		result = run.Run(ctx, client, record, plan, options, func(event run.Event) {
			switch event.Kind {
			case run.Ended:
				// A measured photo has its line once its result is read.
				if event.Entry.Status != folder.StatusSucceeded {
					counts[event.Entry.Status]++
					line(event.Rel, endWords(event.Entry))
				}
			case run.Measured:
				counts[folder.StatusSucceeded]++
				if event.Reason != "" && !event.Entry.ResultGone {
					counts["unread"]++
				}
				line(event.Rel, measuredWords(event))
			case run.Refused:
				counts[folder.StatusRefused]++
				line(event.Rel, "refused by the API: "+codeAndReason(event.Entry.Code, event.Entry.Reason))
			case run.NotSent:
				counts["notSent"]++
				line(event.Rel, "not sent: "+event.Reason)
			}
		})
		code = max(code, summarise(env, base, record, result, counts))
	}

	// The table, whole, of every photo of the folder as it stands.
	why := append(append(notSent, result.NotSent...), held...)
	for _, rel := range result.Unsent {
		if result.Quota != nil {
			why = append(why, folder.Left{Rel: rel, Code: "quota_exceeded", Reason: "the day's analyses were used up; run petiole measure again after midnight UTC"})
		} else {
			why = append(why, folder.Left{Rel: rel, Code: folder.CodeNotSent, Reason: "the run stopped before it was sent; run petiole measure again"})
		}
	}
	summary, err := folder.WriteTable(check, record, why)
	if err != nil {
		fmt.Fprintf(env.Stderr, "petiole measure: the table could not be written to %s: %v\n", summary.Path, reasonOf(err))
		return ExitFailed
	}
	if summary.Marked > 0 {
		fmt.Fprintf(env.Stdout, "The leaves are drawn on the photos in %s.\n", filepath.Join(filepath.Dir(summary.Path), "marked"))
	}
	fmt.Fprintln(env.Stdout, tableWords(summary))

	return code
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
