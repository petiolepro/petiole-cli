# petiole

The command line of the [Petiole API](https://platform.petiole.pro/docs/en/cli): measure plants in photos from a terminal.

It keeps your API key, and measures the leaf area in a folder of photos: it checks the folder, sends the photos as batches of `leaf_area_v1` that the platform runs whether the terminal stays open or not, follows them to their end, and writes beside the photos a table of their leaves and the photos with their leaves drawn. What was sent is recorded, so the next run sends only what is new.

You need an API key of the Petiole Platform. Access is by invitation for now: [ask for access](https://petiole.pro/company/contact/).

The [manual is in the platform's docs](https://platform.petiole.pro/docs/en/cli). Here is the sample folder of [its first tutorial](https://platform.petiole.pro/docs/en/tutorials/measure-a-folder), measured:

```
$ petiole login
Make an API key at https://platform.petiole.pro/keys and paste it here.
API key (it is not shown):
Signed in with ptl_live_…Q7hc, kept in the system's credential store.
This key may use 1 workflow:
  leaf_area_v1

$ cd leaf-photos && petiole measure --plain
Checking /home/me/leaf-photos for leaf_area_v1, which takes JPEG and PNG up to 20 MB.
    11  photos to send
     1  not sent:
          plot-1/leaf-12.heic  HEIC; leaf_area_v1 takes JPEG and PNG
Today, UTC, this key has made 4 analyses, of the 5,000 batch photos a day the organisation may start (the platform's default), so 4,996 are left.
Sending 11 photos in 1 batch of leaf_area_v1; the platform runs them, 10 at a time, whether this goes on or not.
Batch bat_01M8Q31Y3C7BV0JBN3SQBGXGXR made for 11 photos; putting them to its uploads.
Batch bat_01M8Q31Y3C7BV0JBN3SQBGXGXR started: the platform runs it whether this goes on or not.
[ 1/11]  plot-2/leaf-07.jpg  measured: 1 leaf, 45.7 cm²
[ 2/11]  plot-1/leaf-01.jpg  measured: 1 leaf, 32.5 cm²
[ 3/11]  plot-1/leaf-03.jpg  measured: 1 leaf, 70.2 cm²
[ 4/11]  plot-1/leaf-02.jpg  measured: 1 leaf, 37.0 cm²
[ 5/11]  plot-1/leaf-05.jpg  measured: 1 leaf, 53.1 cm²
[ 6/11]  plot-1/leaf-04.jpg  measured: 1 leaf, 43.9 cm²
[ 7/11]  plot-2/leaf-08.jpg  measured: 1 leaf, 34.2 cm²
[ 8/11]  plot-2/leaf-09.jpg  measured: 1 leaf, 36.3 cm²
[ 9/11]  plot-2/leaf-11.jpg  not measured: No ArUco markers found (no_markers)
[10/11]  plot-2/leaf-10.jpg  measured: 1 leaf, 30.2 cm²
Batch bat_01M8Q31Y3C7BV0JBN3SQBGXGXR ended: 11 photos: 10 measured, 1 not measured.
[11/11]  plot-2/leaf-06.jpg  measured: 1 leaf, 31.3 cm²
Done: 11 sent; 10 measured, 1 not measured.
What was sent is recorded in /home/me/leaf-photos/Petiole/sent.json, so the next run sends only what is new.
The leaves are drawn on the photos in /home/me/leaf-photos/Petiole/marked.
/home/me/leaf-photos/Petiole/results.csv: 10 photos measured, 10 leaves; 2 not measured: 1 image_type_not_allowed, 1 no_markers.
```

In a terminal, `petiole` alone shows the folder's check and follows the run live; `--plain` gives the same run in lines.

## Install

In one line:

| System | |
| --- | --- |
| macOS and Linux, with [Homebrew](https://brew.sh) | `brew install petiolepro/tap/petiole` |
| Windows, with [Scoop](https://scoop.sh) | `scoop install https://github.com/petiolepro/petiole-cli/releases/latest/download/petiole.json` |
| Any system | the archive for yours from the [latest release](https://github.com/petiolepro/petiole-cli/releases/latest), checked against its `SHA256SUMS`: the binary in it is the whole of petiole |
| From the source, with [Go](https://go.dev/dl/) 1.27 or later | `go install github.com/petiolepro/petiole-cli/cmd/petiole@latest` |

`brew upgrade petiole` and `scoop update petiole` bring a new release. One binary, for Windows, macOS and Linux, on Intel and ARM. It is not signed: installed by Homebrew or Scoop it runs as it is; downloaded in a browser, macOS asks before running it, and Windows may warn. `winget` is to come: the package waits for its review.

## Documentation

In the platform's docs, at [platform.petiole.pro/docs/en/cli](https://platform.petiole.pro/docs/en/cli):

- [The command line](https://platform.petiole.pro/docs/en/cli): what it needs, and every way to install it.
- [Your key](https://platform.petiole.pro/docs/en/cli/key): where `petiole login` keeps it, and `PETIOLE_API_KEY` for a script.
- [Measuring a folder](https://platform.petiole.pro/docs/en/cli/measure): what is sent, batches and when one stops, the day's limit, the live view, and the files written beside the photos with `results.csv`'s columns.
- [Commands](https://platform.petiole.pro/docs/en/cli/commands): every command with its flags and exit codes. In the terminal, `petiole help`, and `petiole help measure` for one command.

And two tutorials, on a sample folder to download:

- [Measure a folder of leaf photos from the terminal](https://platform.petiole.pro/docs/en/tutorials/measure-a-folder).
- [From results.csv to leaf area by plot](https://platform.petiole.pro/docs/en/tutorials/leaf-area-by-plot), in Python, R or a spreadsheet.

Each release has `commands.json`, its commands, flags, exit codes and table columns as JSON, which the docs are written from.

## Status

Every change is tested on Windows, macOS and Linux, the system's credential store included, and each [release](https://github.com/petiolepro/petiole-cli/releases) says what it changed. The live view and the prompt for the key are the newest part on macOS and Windows: if the view does not look right in your terminal, `petiole measure --plain` gives plain lines, and `petiole login --with-key < key.txt` takes the key without the prompt. Either way, [tell us](#issues).

## Issues

Something wrong, or missing? [Open an issue](https://github.com/petiolepro/petiole-cli/issues) with what you ran, what it said, and your system. Leave your key out of it: its last four characters, as `petiole status` shows them, are enough. A security problem goes to us [privately](https://petiole.pro/company/contact/), not in an issue.

The command line is made by the Petiole team, and pull requests are not taken: an issue is the way to tell us.

## Licence

MIT. See [LICENSE](LICENSE).
