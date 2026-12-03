package run

import (
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/petiolepro/petiole-cli/internal/folder"
)

// The record keeps a batch's status, and a photo's in its batch, in the
// API's own words, and the run decides by them. They are held here to
// the spec pinned beside the client: a status the API renames, or adds,
// fails when its spec is pinned.
func TestTheRecordsStatusesAreTheSpecs(t *testing.T) {
	data, err := os.ReadFile("../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Enum []string `yaml:"enum"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}

	batch := []string{folder.BatchUploading, folder.BatchQueued, folder.BatchRunning, folder.BatchEnded, folder.BatchCancelled, folder.BatchExpired}
	if got := spec.Components.Schemas["BatchStatus"].Enum; !slices.Equal(got, batch) {
		t.Errorf("the spec's batch is %v, and the record's %v", got, batch)
	}
	item := spec.Components.Schemas["BatchItemStatus"].Enum
	for _, status := range []string{folder.StatusPending, folder.StatusSkipped, folder.StatusStarted, folder.StatusRunning, folder.StatusSucceeded, folder.StatusCancelled, folder.StatusFailed} {
		if !slices.Contains(item, status) {
			t.Errorf("%s is not a status of the spec's batch item: %v", status, item)
		}
	}
}
