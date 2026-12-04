package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

var archives = func() []Archive {
	var all []Archive
	for i, target := range Targets {
		all = append(all, Archive{Target: target, Name: archiveName("1.2.3", target), SHA256: strings.Repeat(string(rune('a'+i)), 64)})
	}
	return all
}()

func TestTheArchivesAreNamedBySystem(t *testing.T) {
	if got := archiveName("1.2.3", Target{"windows", "arm64"}); got != "petiole_1.2.3_windows_arm64.zip" {
		t.Fatalf("name = %q", got)
	}
	if got := archives[0].URL("1.2.3"); got != "https://github.com/petiolepro/petiole-cli/releases/download/v1.2.3/petiole_1.2.3_darwin_amd64.tar.gz" {
		t.Fatalf("url = %q", got)
	}
	sums := Checksums(archives)
	if lines := strings.Split(strings.TrimSpace(sums), "\n"); len(lines) != 6 || !strings.HasSuffix(lines[0], "  petiole_1.2.3_darwin_amd64.tar.gz") {
		t.Fatalf("SHA256SUMS:\n%s", sums)
	}
}

func TestTheFormulaHasEachArchiveForItsSystem(t *testing.T) {
	formula := Formula("1.2.3", archives)

	for _, a := range archives {
		if a.OS == "windows" {
			if strings.Contains(formula, a.Name) {
				t.Errorf("the formula has %s", a.Name)
			}
			continue
		}
		want := "url \"" + a.URL("1.2.3") + "\"\n      sha256 \"" + a.SHA256 + "\""
		if !strings.Contains(formula, want) {
			t.Errorf("the formula lacks %s with its checksum", a.Name)
		}
	}
	arm := strings.Index(formula, "on_macos do\n    on_arm do\n      url \"https://github.com/petiolepro/petiole-cli/releases/download/v1.2.3/petiole_1.2.3_darwin_arm64.tar.gz\"")
	completions := `generate_completions_from_executable(bin/"petiole", "completion", shells: [:bash, :zsh, :fish])`
	if arm < 0 || !strings.Contains(formula, `assert_match "petiole 1.2.3"`) || !strings.Contains(formula, completions) || len(description) >= 80 {
		t.Fatalf("formula:\n%s", formula)
	}
}

func TestScoopsManifestIsJSONOfTheWindowsArchives(t *testing.T) {
	var manifest struct {
		Version      string
		Bin          string
		Notes        []string
		Architecture map[string]struct{ URL, Hash string }
		Autoupdate   struct {
			Architecture map[string]struct{ URL string }
			Hash         struct{ URL string }
		}
	}
	if err := json.Unmarshal([]byte(Scoop("1.2.3", archives)), &manifest); err != nil {
		t.Fatal(err)
	}
	x64, arm := manifest.Architecture["64bit"], manifest.Architecture["arm64"]
	if manifest.Version != "1.2.3" || manifest.Bin != "petiole.exe" || x64.URL != find(archives, "windows", "amd64").URL("1.2.3") || x64.Hash != find(archives, "windows", "amd64").SHA256 || arm.Hash != find(archives, "windows", "arm64").SHA256 {
		t.Fatalf("manifest = %+v", manifest)
	}
	if len(manifest.Notes) != 2 || manifest.Notes[1] != "    petiole completion powershell | Out-String | Invoke-Expression" {
		t.Fatalf("notes = %q", manifest.Notes)
	}
	if manifest.Autoupdate.Architecture["64bit"].URL != "https://github.com/petiolepro/petiole-cli/releases/download/v$version/petiole_$version_windows_amd64.zip" || manifest.Autoupdate.Hash.URL != "$baseurl/SHA256SUMS" {
		t.Fatalf("autoupdate = %+v", manifest.Autoupdate)
	}
}

func TestWingetsManifestsAreYAMLOfTheWindowsArchives(t *testing.T) {
	manifests := Winget("1.2.3", archives, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if len(manifests) != 3 {
		t.Fatalf("%d manifests", len(manifests))
	}
	types := map[string]map[string]any{}
	for name, text := range manifests {
		var manifest map[string]any
		if err := yaml.Unmarshal([]byte(text), &manifest); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, text)
		}
		if manifest["PackageIdentifier"] != "Petiole.Petiole" || manifest["PackageVersion"] != "1.2.3" || manifest["ManifestVersion"] != "1.28.0" {
			t.Errorf("%s: %v", name, manifest)
		}
		types[manifest["ManifestType"].(string)] = manifest
	}
	installer := types["installer"]
	installers := installer["Installers"].([]any)
	first := installers[0].(map[string]any)
	if installer["NestedInstallerType"] != "portable" || len(installers) != 2 || first["Architecture"] != "x64" ||
		first["InstallerSha256"] != strings.ToUpper(find(archives, "windows", "amd64").SHA256) || !strings.HasPrefix(fmt.Sprint(installer["ReleaseDate"]), "2026-12-01") {
		t.Fatalf("installer = %v", installer)
	}
	if locale := types["defaultLocale"]; locale["ShortDescription"] != description || locale["Publisher"] != "Petiole LTD" || locale["License"] != "MIT" ||
		// winget's validator is refused by petiole.pro; GitHub answers it.
		locale["PublisherUrl"] != "https://github.com/petiolepro" {
		t.Fatalf("locale = %v", locale)
	}
	if types["version"]["DefaultLocale"] != "en-US" {
		t.Fatalf("version = %v", types["version"])
	}
}

func TestTheNotesSayHowToInstallAndTheChecksums(t *testing.T) {
	notes := Notes("1.2.3", archives)

	for _, want := range []string{"brew install petiolepro/tap/petiole", "scoop install https://github.com/petiolepro/petiole-cli/releases/latest/download/petiole.json", Checksums(archives)} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes lack %q", want)
		}
	}
}

func TestCommandsJSONIsPetioleWrittenOutForItsVersion(t *testing.T) {
	text, err := Reference("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Schema   int    `json:"schema"`
		Version  string `json:"version"`
		Commands []struct {
			Name string `json:"name"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(text), &reference); err != nil {
		t.Fatalf("commands.json is no JSON: %v", err)
	}
	if reference.Schema != 1 || reference.Version != "1.2.3" || len(reference.Commands) == 0 {
		t.Fatalf("commands.json: %+v", reference)
	}
	if again, _ := Reference("1.2.3"); again != text {
		t.Fatal("commands.json is not the same twice")
	}
}

func TestTheChecksumsListCommandsJSON(t *testing.T) {
	sums := append(append([]Archive(nil), archives...), Archive{Name: ReferenceName, SHA256: strings.Repeat("f", 64)})

	if !strings.Contains(Checksums(sums), strings.Repeat("f", 64)+"  commands.json\n") {
		t.Fatalf("SHA256SUMS lacks commands.json:\n%s", Checksums(sums))
	}
}
