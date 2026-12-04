package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/petiolepro/petiole-cli/internal/credentials"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// latestURL is GitHub's answer to which release of petiole is the latest.
const latestURL = "https://api.github.com/repos/petiolepro/petiole-cli/releases/latest"

// clockSlack is how far this computer's clock may be from the API's and
// be said to agree: the API's Date header says its time to the second.
const clockSlack = 2 * time.Second

// clockOff is how far the clock may be before an upload to a signed
// address is at risk of being refused.
const clockOff = time.Minute

// doctor says, in one answer to paste into an issue, what a person is
// asked for when something is wrong: petiole's version and the latest,
// the system, the terminal, where the key is kept and its last four
// characters, whether the API answers and how fast, the key's workflows,
// and this computer's clock against the API's. Never the key.
func doctor(ctx context.Context, env Env) int {
	var wrong []string
	line := func(label, text string) { fmt.Fprintf(env.Stdout, "%-11s  %s\n", label, text) }

	line("petiole", versionWords(ctx, env))
	line("System", runtime.GOOS+"/"+runtime.GOARCH)
	line("Terminal", terminalWords(env))

	base, account, err := origin(env)
	if err != nil {
		line("API", err.Error())
		wrong = append(wrong, "the API's address")
		return doctorEnd(env, wrong)
	}
	key, source, err := env.Store(account).Get()
	switch {
	case errors.Is(err, credentials.ErrNoKey):
		line("Key", "none: not signed in. "+signInWords)
		wrong = append(wrong, "no key")
	case err != nil:
		line("Key", "the key kept on this computer could not be read: "+err.Error())
		wrong = append(wrong, "the key kept")
	default:
		line("Key", Mask(key)+", "+source.Words())
	}

	client := env.Client(base, key)
	before := env.now()
	answer, err := client.Answer(ctx)
	after := env.now()
	took := fmt.Sprintf("%d ms", answer.Took.Milliseconds())
	switch {
	case err != nil:
		line("API", fmt.Sprintf("%s did not answer, after %s: %v", base, took, err))
		wrong = append(wrong, "the API")
	case answer.Status == http.StatusUnauthorized && key != "":
		line("API", fmt.Sprintf("%s answered in %s, and refused the key: make a new one at %s", base, took, KeysPage))
		wrong = append(wrong, "the key refused")
	case answer.Status >= 300 && key != "":
		line("API", fmt.Sprintf("%s answered %d, in %s", base, answer.Status, took))
		wrong = append(wrong, "the API")
	default:
		line("API", fmt.Sprintf("%s answered in %s", base, took))
	}
	if err == nil && answer.Status < 300 {
		if workflows, err := keyWorkflows(ctx, env, client, base); err != nil {
			line("Workflows", "could not be read: "+explain(err, base))
		} else if len(workflows) == 0 {
			line("Workflows", "none: a key's workflows are chosen when it is made")
		} else {
			names := make([]string, len(workflows))
			for i, workflow := range workflows {
				names[i] = folder.Name(workflow.ID)
			}
			line("Workflows", strings.Join(names, ", "))
		}
	}
	if err == nil && !answer.Date.IsZero() {
		// The Date header says the API's time to the second, cut: on
		// average it is half a second later than it says.
		here := before.Add(after.Sub(before) / 2)
		words, off := clockWords(here.Sub(answer.Date.Add(time.Second / 2)))
		line("Clock", words)
		if off {
			wrong = append(wrong, "this computer's clock")
		}
	}

	return doctorEnd(env, wrong)
}

// doctorEnd says what was found wrong, if anything, and the exit code.
func doctorEnd(env Env, wrong []string) int {
	if len(wrong) == 0 {
		fmt.Fprintln(env.Stdout, "Nothing was found wrong.")
		return ExitOK
	}
	fmt.Fprintf(env.Stdout, "To look at, above: %s.\n", strings.Join(wrong, ", "))

	return ExitFailed
}

// versionWords says petiole's version and how it stands to the latest
// release, when that can be asked.
func versionWords(ctx context.Context, env Env) string {
	version := strings.TrimPrefix(env.Version, "v")
	if env.Latest == nil {
		return version
	}
	latest, err := env.Latest(ctx)
	switch {
	case err != nil:
		return version + "; the latest release could not be read: " + err.Error()
	case latest == version:
		return version + ", the latest"
	case release.MatchString(version) && compareVersions(version, latest) < 0:
		return version + "; the latest is " + latest + ": brew upgrade petiole, or scoop update petiole, brings it"
	}

	return version + "; the latest release is " + latest
}

// release is a version of a release, not of a build of its own.
var release = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// terminalWords says the terminal petiole writes to, and whether the live
// view runs in it.
func terminalWords(env Env) string {
	term := env.Getenv(EnvTerm)
	if term == "" {
		term = "no TERM"
	}
	colour := "in colour"
	if env.Getenv(EnvNoColor) != "" {
		colour = "without colours, as " + EnvNoColor + " asks"
	}
	switch {
	case env.Screen != nil:
		width, height := env.Screen.Size()
		return fmt.Sprintf("%s, %d by %d, %s: the live view runs in it", term, width, height, colour)
	case env.Getenv(EnvTerm) == TermDumb:
		return term + ": plain lines, no live view, as " + EnvTerm + "=" + TermDumb + " asks"
	}

	return term + ": the input or the output is no terminal, so plain lines, no live view"
}

// clockWords says how far this computer's clock is from the API's, and
// whether that is far enough to have an upload refused.
func clockWords(off time.Duration) (string, bool) {
	far := off
	if far < 0 {
		far = -far
	}
	if far <= clockSlack {
		return "this computer's agrees with the API's", false
	}
	way := "ahead of"
	if off < 0 {
		way = "behind"
	}
	words := fmt.Sprintf("this computer's is %s %s the API's", spanWords(far), way)
	if far < clockOff {
		return words, false
	}

	return words + ": an upload is refused by a clock minutes off, so set this computer's time", true
}

// spanWords says a length of time to the second, as a person reads it.
func spanWords(d time.Duration) string {
	d = d.Round(time.Second)
	hours, minutes, seconds := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	var parts []string
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d h", hours))
	}
	if minutes > 0 {
		parts = append(parts, fmt.Sprintf("%d min", minutes))
	}
	if seconds > 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%d s", seconds))
	}

	return strings.Join(parts, " ")
}

// LatestRelease is the version of petiole's latest release, as GitHub
// says it, without its v. It sends nothing of this computer's but that
// it is petiole asking.
func LatestRelease(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "petiole-cli")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub answered %s", response.Status)
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(response.Body).Decode(&release); err != nil || release.Tag == "" {
		return "", fmt.Errorf("GitHub's answer has no release")
	}

	return strings.TrimPrefix(release.Tag, "v"), nil
}
