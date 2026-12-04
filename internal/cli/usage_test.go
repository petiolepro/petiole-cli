package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/petiolepro/petiole-cli/internal/credentials"
)

const twoDays = `{"object":"usage","from":"2026-12-03","to":"2026-12-04","days":[` +
	`{"date":"2026-12-03","workflow":"calibration_v1","succeeded":15,"cancelled":1,"failed":0},` +
	`{"date":"2026-12-03","workflow":"leaf_area_v1","succeeded":10,"cancelled":1,"failed":0},` +
	`{"date":"2026-12-04","workflow":"leaf_area_v1","succeeded":40,"cancelled":22,"failed":2}],"predictions":[]}`

func usageFixture(t *testing.T, today string) *fixture {
	t.Helper()
	f := newFixture(t)
	f.env[credentials.EnvKey] = testKey
	at, err := time.Parse(time.DateOnly, today)
	if err != nil {
		t.Fatal(err)
	}
	f.now = func() time.Time { return at.Add(15 * time.Hour) }
	f.usage = twoDays

	return f
}

func TestUsageSaysEachDaysAnalysesAndWhatIsLeftOfToday(t *testing.T) {
	f := usageFixture(t, "2026-12-04")
	if code := f.run("usage", "--from", "2026-12-03"); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.output())
	}
	want := `2026-12-03
  calibration  16 ended: 15 succeeded, 1 cancelled
  leaf_area    11 ended: 10 succeeded, 1 cancelled
2026-12-04
  leaf_area    64 ended: 40 succeeded, 22 cancelled, 2 failed
91 analyses of this key ended from 2026-12-03 to 2026-12-04, UTC.
Today, UTC, this key has made 64 analyses, of the 5,000 batch photos a day the organisation may start (the platform's default), so 4,936 are left.
`
	if f.stdout.String() != want {
		t.Errorf("usage:\n%s\nnot\n%s", f.stdout.String(), want)
	}

	f.run("usage", "--from", "2026-12-03", "--json")
	var got usageJSON
	if err := json.Unmarshal(f.stdout.Bytes(), &got); err != nil || got.From != "2026-12-03" || got.To != "2026-12-04" || len(got.Days) != 3 ||
		got.Today == nil || *got.Today != (todayJSON{Date: "2026-12-04", Ended: 64, DailyLimit: 5000, Left: 4936}) {
		t.Errorf("usage --json: %v\n%s", err, f.stdout.String())
	}
}

// A range without today says nothing of today; an API without batches
// counts against the analyses a day sent alone; none ended says so.
func TestUsageOfOtherDays(t *testing.T) {
	f := usageFixture(t, "2026-12-10")
	f.run("usage", "--from", "2026-12-03", "--to", "2026-12-04")
	if strings.Contains(f.stdout.String(), "Today") || !strings.Contains(f.stdout.String(), "91 analyses of this key ended from 2026-12-03 to 2026-12-04, UTC.\n") {
		t.Errorf("past days:\n%s", f.output())
	}
	f.run("usage", "--from", "2026-12-03", "--to", "2026-12-04", "--json")
	if strings.Contains(f.stdout.String(), `"today"`) {
		t.Errorf("past days' JSON has today:\n%s", f.stdout.String())
	}

	f.usage, f.noBatches = "", true
	if code := f.run("usage"); code != ExitOK || f.stdout.String() != "No analysis of this key ended on 2026-12-10, UTC.\n"+
		"Today, UTC, this key has made 0 of the 500 analyses a day it may make (the platform's default), so 500 are left.\n" {
		t.Errorf("none, today: exit %d\n%s", code, f.output())
	}
	f.run("usage", "--json")
	if !strings.Contains(f.stdout.String(), `"days": []`) || !strings.Contains(f.stdout.String(), `"dailyLimit": 500`) {
		t.Errorf("none, JSON:\n%s", f.stdout.String())
	}
}

func TestUsageRefusesDaysItCannotRead(t *testing.T) {
	f := usageFixture(t, "2026-12-04")
	for args, want := range map[string]string{
		"--from 2026-12-31":                 "",
		"--from 4/12/2026":                  "petiole usage: --from 4/12/2026 is no date such as 2026-12-01\n",
		"--to yesterday":                    "petiole usage: --to yesterday is no date such as 2026-12-31\n",
		"--from 2026-12-05 --to 2026-12-04": "petiole usage: --from 2026-12-05 is after --to 2026-12-04\n",
		"--from 2026-01-01 --to 2026-12-04": "petiole usage: 338 days from 2026-01-01 to 2026-12-04: the API reads at most 92 at once\n",
	} {
		code := f.run(append([]string{"usage"}, strings.Fields(args)...)...)
		if want == "" {
			if code != ExitOK {
				t.Errorf("%s: exit %d\n%s", args, code, f.output())
			}
			continue
		}
		if code != ExitUsage || f.stderr.String() != want {
			t.Errorf("%s: exit %d\n%s", args, code, f.output())
		}
	}
	if got, _, _ := usageRange("", "2026-12-01", "2026-12-04"); got != "2026-12-01" {
		t.Errorf("--to alone reads from %s", got)
	}
}
