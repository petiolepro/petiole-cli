package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// usageOptions are petiole usage's flags.
type usageOptions struct {
	from, to string
	asJSON   bool
}

// maxUsageDays is the longest range the API reads at once.
const maxUsageDays = 92

// usageJSON is `petiole usage --json`: the API's days, under its names,
// and, when the range has today, what is left of today's limit as
// petiole measure counts it.
type usageJSON struct {
	From  string         `json:"from"`
	To    string         `json:"to"`
	Days  []api.UsageDay `json:"days"`
	Today *todayJSON     `json:"today,omitempty"`
}

type todayJSON struct {
	Date       string `json:"date"`
	Ended      int    `json:"ended"`
	DailyLimit int    `json:"dailyLimit"`
	Left       int    `json:"left"`
}

// runUsage says the key's analyses that ended from one day to another, by
// day, workflow and outcome, as GET /v1/usage gives them; today's unless
// asked, with what is left of the day's limit.
func runUsage(ctx context.Context, env Env, o usageOptions) int {
	const name = "petiole usage"
	today := env.now().UTC().Format(time.DateOnly)
	from, to, problem := usageRange(o.from, o.to, today)
	if problem != "" {
		fmt.Fprintf(env.Stderr, "%s: %s\n", name, problem)
		return ExitUsage
	}
	client, base, code := signedIn(env, name)
	if client == nil {
		return code
	}
	usage, err := client.Usage(ctx, from, to)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %s\n", name, explain(err, base))
		return ExitFailed
	}
	var day *todayJSON
	dayLine := ""
	if from <= today && today <= to {
		batches := true
		if _, err := client.Batches(ctx); api.Absent(err) {
			batches = false
		} else if err != nil {
			fmt.Fprintf(env.Stderr, "%s: %s\n", name, explain(err, base))
			return ExitFailed
		}
		day = &todayJSON{Date: today, DailyLimit: DefaultDailyLimit}
		if batches {
			day.DailyLimit = DefaultBatchDailyLimit
		}
		for _, d := range usage.Days {
			if d.Date == today {
				day.Ended += d.Ended()
			}
		}
		day.Left = max(day.DailyLimit-day.Ended, 0)
		dayLine = dayWords(day.Ended, day.DailyLimit, batches, " (the platform's default)")
	}

	if o.asJSON {
		days := usage.Days
		if days == nil {
			days = []api.UsageDay{}
		}
		writeJSON(env.Stdout, usageJSON{From: from, To: to, Days: days, Today: day})
		return ExitOK
	}
	span := "on " + from
	if from != to {
		span = "from " + from + " to " + to
	}
	if len(usage.Days) == 0 {
		fmt.Fprintf(env.Stdout, "No analysis of this key ended %s, UTC.\n", span)
		if dayLine != "" {
			fmt.Fprintln(env.Stdout, dayLine)
		}
		return ExitOK
	}
	nameWidth, countWidth := 0, 0
	for _, d := range usage.Days {
		nameWidth = max(nameWidth, len(folder.Name(d.Workflow)))
		countWidth = max(countWidth, len(fmt.Sprint(d.Ended())))
	}
	total, date := 0, ""
	for _, d := range usage.Days {
		if d.Date != date {
			date = d.Date
			fmt.Fprintln(env.Stdout, date)
		}
		total += d.Ended()
		fmt.Fprintf(env.Stdout, "  %-*s  %*d ended: %s\n", nameWidth, folder.Name(d.Workflow), countWidth, d.Ended(), outcomeWords(d))
	}
	fmt.Fprintf(env.Stdout, "%s %s of this key ended %s, UTC.\n", thousands(total), plural(total, "analysis", "analyses"), span)
	if dayLine != "" {
		fmt.Fprintln(env.Stdout, dayLine)
	}

	return ExitOK
}

// usageRange is the days to read, from the flags given: today unless
// asked, one day when only --to is, and at most maxUsageDays; or what is
// wrong with them.
func usageRange(from, to, today string) (string, string, string) {
	for _, given := range []struct{ flag, date, example string }{{"--from", from, "2026-12-01"}, {"--to", to, "2026-12-31"}} {
		if _, err := time.Parse(time.DateOnly, given.date); given.date != "" && err != nil {
			return "", "", fmt.Sprintf("%s %s is no date such as %s", given.flag, given.date, given.example)
		}
	}
	if to == "" {
		to = today
		if from > today {
			to = from
		}
	}
	if from == "" {
		from = to
	}
	first, _ := time.Parse(time.DateOnly, from)
	last, _ := time.Parse(time.DateOnly, to)
	switch days := int(last.Sub(first).Hours()/24) + 1; {
	case days < 1:
		return "", "", fmt.Sprintf("--from %s is after --to %s", from, to)
	case days > maxUsageDays:
		return "", "", fmt.Sprintf("%d days from %s to %s: the API reads at most %d at once", days, from, to, maxUsageDays)
	}

	return from, to, ""
}

// outcomeWords says how a day's analyses of a workflow ended, in the
// API's words, those with none left out.
func outcomeWords(d api.UsageDay) string {
	var parts []string
	for _, part := range []struct {
		n     int
		words string
	}{{d.Succeeded, "succeeded"}, {d.Cancelled, "cancelled"}, {d.Failed, "failed"}} {
		if part.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", part.n, part.words))
		}
	}

	return strings.Join(parts, ", ")
}
