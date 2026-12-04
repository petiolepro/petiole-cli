package cli

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// printVersions says when a folder's photos were measured, or ended
// without a measurement, by another version of the workflow's
// measurement than the one live now; that those it did not measure may be
// measured now; and how to measure the folder afresh. A photo of a record
// of petiole 0.7.0 or earlier has no version, and is left out.
func printVersions(env Env, record *folder.Record, workflow api.Workflow) {
	live := workflow.AlgorithmVersion
	if live == "" {
		return
	}
	measured, notMeasured := map[string]int{}, map[string]int{}
	for _, entry := range record.Photos {
		version := entry.AlgorithmVersion
		switch {
		case version == "":
		case entry.Status == folder.StatusSucceeded && found(entry):
			measured[version]++
		case entry.Status == folder.StatusSucceeded && entry.HasResult(), entry.Status == folder.StatusCancelled:
			notMeasured[version]++
		}
	}
	current := measured[live]
	delete(measured, live)
	delete(notMeasured, live)
	if len(measured) == 0 && len(notMeasured) == 0 {
		return
	}

	name := folder.Name(workflow.ID)
	if len(measured) > 0 {
		words := name + " measured " + byVersion(measured, "of these photos")
		if current > 0 {
			fmt.Fprintf(env.Stdout, "%s, and %d with %s, the version live now.\n", strings.TrimSuffix(words, "."), current, live)
		} else {
			fmt.Fprintf(env.Stdout, "%s; the version live now is %s.\n", words, live)
		}
	}
	if len(notMeasured) > 0 {
		fmt.Fprintf(env.Stdout, "%s did not measure %s; %s, live now, may measure %s.\n",
			name, byVersion(notMeasured, "of these photos"), live, plural(total(notMeasured), "it", "them"))
	}
	fmt.Fprintf(env.Stdout, "To measure the folder afresh with %s, move %s away and run petiole measure again: every photo is sent again.\n",
		live, path.Join(folder.OutOf(record.Of()), folder.RecordName))
}

// found says the photo's result has a leaf, or an object.
func found(entry *folder.Entry) bool {
	return (entry.Leaves != nil && len(*entry.Leaves) > 0) || (entry.Objects != nil && len(*entry.Objects) > 0)
}

// byVersion says counts by version, oldest first: "12 of these photos
// with version 1.0.0, and 3 with 1.0.5".
func byVersion(counts map[string]int, what string) string {
	versions := make([]string, 0, len(counts))
	for version := range counts {
		versions = append(versions, version)
	}
	slices.SortFunc(versions, compareVersions)
	parts := make([]string, len(versions))
	for i, version := range versions {
		if i == 0 {
			parts[i] = fmt.Sprintf("%d %s with version %s", counts[version], what, version)
		} else {
			parts[i] = fmt.Sprintf("%d with %s", counts[version], version)
		}
	}
	if len(parts) == 1 {
		return parts[0]
	}

	return strings.Join(parts[:len(parts)-1], ", ") + ", and " + parts[len(parts)-1]
}

// compareVersions orders versions such as 1.9.0 and 1.10.0 by their
// numbers, part by part; a part that is no number, as text.
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, errX := strconv.Atoi(as[i])
		y, errY := strconv.Atoi(bs[i])
		switch {
		case errX == nil && errY == nil && x != y:
			return x - y
		case (errX != nil || errY != nil) && as[i] != bs[i]:
			return strings.Compare(as[i], bs[i])
		}
	}

	return len(as) - len(bs)
}

func total(counts map[string]int) int {
	n := 0
	for _, count := range counts {
		n += count
	}

	return n
}
