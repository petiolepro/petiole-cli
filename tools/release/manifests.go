package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	// description is under the 80 characters Homebrew's audit takes.
	description = "Measure plants in photos with the Petiole API"
	homepage    = "https://github.com/" + Repo
	publisher   = "Petiole LTD"
)

// quoted is a string as YAML and Ruby read it, whatever it holds.
func quoted(text string) string {
	data, _ := json.Marshal(text)
	return string(data)
}

// Formula is Homebrew's formula for the release, for a tap:
// brew install petiolepro/tap/petiole.
func Formula(version string, archives []Archive) string {
	block := func(os, arch string) string {
		a := find(archives, os, arch)
		return fmt.Sprintf("      url \"%s\"\n      sha256 \"%s\"", a.URL(version), a.SHA256)
	}

	return fmt.Sprintf(`# Written by tools/release for v%[1]s. Do not change it by hand.
class Petiole < Formula
  desc %[2]s
  homepage "%[3]s"
  version "%[1]s"
  license "MIT"

  on_macos do
    on_arm do
%[4]s
    end
    on_intel do
%[5]s
    end
  end

  on_linux do
    on_arm do
%[6]s
    end
    on_intel do
%[7]s
    end
  end

  def install
    bin.install "petiole"
    generate_completions_from_executable(bin/"petiole", "completion", shells: [:bash, :zsh, :fish])
  end

  test do
    assert_match "petiole %[1]s", shell_output("#{bin}/petiole version")
  end
end
`, version, quoted(description), homepage, block("darwin", "arm64"), block("darwin", "amd64"), block("linux", "arm64"), block("linux", "amd64"))
}

// Scoop is Scoop's manifest for the release, served beside it, so
// scoop install https://github.com/petiolepro/petiole-cli/releases/latest/download/petiole.json
// installs the latest in one line, and scoop update follows the releases.
func Scoop(version string, archives []Archive) string {
	arch := func(a string) map[string]string {
		archive := find(archives, "windows", a)
		return map[string]string{"url": archive.URL(version), "hash": archive.SHA256}
	}
	pattern := fmt.Sprintf("https://github.com/%s/releases/download/v$version/petiole_$version_windows_%%s.zip", Repo)
	manifest := map[string]any{
		"version":     version,
		"description": description,
		"homepage":    homepage,
		"license":     "MIT",
		"architecture": map[string]any{
			"64bit": arch("amd64"),
			"arm64": arch("arm64"),
		},
		"bin":      "petiole.exe",
		"notes":    scoopNotes,
		"checkver": map[string]string{"github": homepage},
		"autoupdate": map[string]any{
			"architecture": map[string]any{
				"64bit": map[string]string{"url": fmt.Sprintf(pattern, "amd64")},
				"arm64": map[string]string{"url": fmt.Sprintf(pattern, "arm64")},
			},
			"hash": map[string]string{"url": "$baseurl/SHA256SUMS"},
		},
	}
	data, _ := json.MarshalIndent(manifest, "", "    ")

	return string(data) + "\n"
}

// scoopNotes are what Scoop says once petiole is installed: the line
// that has PowerShell complete petiole on Tab, which Scoop cannot put in
// a profile itself.
var scoopNotes = []string{
	"To complete petiole's commands on Tab in PowerShell, add this line to your profile, $PROFILE:",
	"    petiole completion powershell | Out-String | Invoke-Expression",
}

// wingetID is the package's identifier in winget's repository.
const wingetID = "Petiole.Petiole"

// Winget is winget's three manifests for the release, by file name, for a
// pull request to microsoft/winget-pkgs at manifests/p/Petiole/Petiole/<version>/:
// winget install Petiole.Petiole once it is merged.
func Winget(version string, archives []Archive, date time.Time) map[string]string {
	head := "# Written by tools/release for v" + version + ".\n# yaml-language-server: $schema=https://aka.ms/winget-manifest.%s.1.28.0.schema.json\n\n"
	installer := func(arch, wingetArch string) string {
		a := find(archives, "windows", arch)
		return fmt.Sprintf("  - Architecture: %s\n    InstallerUrl: %s\n    InstallerSha256: %s\n", wingetArch, a.URL(version), strings.ToUpper(a.SHA256))
	}

	return map[string]string{
		wingetID + ".yaml": fmt.Sprintf(head, "version") + fmt.Sprintf(`PackageIdentifier: %s
PackageVersion: %s
DefaultLocale: en-US
ManifestType: version
ManifestVersion: 1.28.0
`, wingetID, version),
		wingetID + ".installer.yaml": fmt.Sprintf(head, "installer") + fmt.Sprintf(`PackageIdentifier: %s
PackageVersion: %s
InstallerType: zip
NestedInstallerType: portable
NestedInstallerFiles:
  - RelativeFilePath: petiole.exe
    PortableCommandAlias: petiole
ReleaseDate: %s
Installers:
%s%sManifestType: installer
ManifestVersion: 1.28.0
`, wingetID, version, date.Format("2006-01-02"), installer("amd64", "x64"), installer("arm64", "arm64")),
		wingetID + ".locale.en-US.yaml": fmt.Sprintf(head, "defaultLocale") + fmt.Sprintf(`PackageIdentifier: %s
PackageVersion: %s
PackageLocale: en-US
Publisher: %s
PublisherUrl: https://github.com/petiolepro
PackageName: petiole
PackageUrl: %s
License: MIT
LicenseUrl: %s/blob/main/LICENSE
ShortDescription: %s
Moniker: petiole
Tags:
  - agriculture
  - leaf-area
  - plants
ManifestType: defaultLocale
ManifestVersion: 1.28.0
`, wingetID, version, quoted(publisher), homepage, homepage, quoted(description)),
	}
}

// Notes is the release's notes: how to install it, and its checksums.
func Notes(version string, archives []Archive) string {
	return fmt.Sprintf(`Install, or update, in one line:

- **macOS and Linux**, with [Homebrew](https://brew.sh): `+"`brew install petiolepro/tap/petiole`"+`
- **Windows**, with [Scoop](https://scoop.sh): `+"`scoop install https://github.com/%s/releases/latest/download/petiole.json`"+`
- **Any system**: the archive of yours below; the binary in it is petiole, whole.

Then `+"`petiole login`"+`, with a key from https://platform.petiole.pro/keys, and `+"`petiole`"+` in a folder of photos.

The binaries are not signed. Installed by Homebrew or Scoop, they run as they are; downloaded in a browser, macOS asks before running one, and Windows may warn.

Checksums (SHA-256):

`+"```"+`
%s`+"```"+`
`, Repo, Checksums(archives))
}
