# petiole

The command line of the [Petiole API](https://platform.petiole.pro/docs/en/home): measure plants in photos from a terminal.

It keeps your API key, and measures the leaf area in a folder of photos: it checks the folder, sends the photos as batches of `leaf_area_v1` that the platform runs whether the terminal stays open or not, follows them to their end, and writes beside the photos a table of their leaves and the photos with their leaves drawn. What was sent is recorded, so the next run sends only what is new.

You need an API key of the Petiole Platform. Access is by invitation for now: [ask for access](https://petiole.pro/company/contact/).

```
$ petiole login
Make an API key at https://platform.petiole.pro/keys and paste it here.
API key (it is not shown):
Signed in with ptl_live_…Q7hc, kept in the system's credential store.
This key may use 1 workflow:
  leaf_area_v1

$ petiole status
Key        ptl_live_…Q7hc, kept in the system's credential store
API        https://api.petiole.pro
Workflows  leaf_area_v1  Leaf area

$ cd trial-2026-05 && petiole measure
Checking /home/me/trial-2026-05 for leaf_area_v1, which takes JPEG and PNG up to 20 MB.
    100  photos to send
      2  other files, which are no images: left alone
      1  not sent:
          IMG_0001.HEIC  HEIC; leaf_area_v1 takes JPEG and PNG
Today, UTC, this key has made 12 analyses, of the 5,000 batch photos a day the organisation may start (the platform's default), so 4,988 are left.
Sending 100 photos in 1 batch of leaf_area_v1; the platform runs them, 10 at a time, whether this goes on or not.
Batch bat_01KBH7Z9Q4C8M2N5P6R3S7T1VW made for 100 photos; putting them to its uploads.
Batch bat_01KBH7Z9Q4C8M2N5P6R3S7T1VW started: the platform runs it whether this goes on or not.
[  1/100]  plot 1/IMG_0003.jpg  measured: 2 leaves, 61.4 cm²
[  2/100]  plot 1/IMG_0001.jpg  not measured: The photo does not show the calibration pad (no_markers)
…
Batch bat_01KBH7Z9Q4C8M2N5P6R3S7T1VW ended: 100 photos: 99 measured, 1 not measured.
Done: 100 sent; 99 measured, 1 not measured.
What was sent is recorded in /home/me/trial-2026-05/Petiole/sent.json, so the next run sends only what is new.
The leaves are drawn on the photos in /home/me/trial-2026-05/Petiole/marked.
/home/me/trial-2026-05/Petiole/results.csv: 99 photos measured, 187 leaves; 2 not measured: 1 image_type_not_allowed, 1 no_markers.
```

## Install

In one line:

| System | |
| --- | --- |
| macOS and Linux, with [Homebrew](https://brew.sh) | `brew install petiolepro/tap/petiole` |
| Windows, with [Scoop](https://scoop.sh) | `scoop install https://github.com/petiolepro/petiole-cli/releases/latest/download/petiole.json` |
| Any system | the archive for yours from the [latest release](https://github.com/petiolepro/petiole-cli/releases/latest), checked against its `SHA256SUMS`: the binary in it is the whole of petiole |
| From the source, with [Go](https://go.dev/dl/) 1.27 or later | `go install github.com/petiolepro/petiole-cli/cmd/petiole@latest` |

`brew upgrade petiole` and `scoop update petiole` bring a new release. One binary, for Windows, macOS and Linux, on Intel and ARM. It is not signed: installed by Homebrew or Scoop it runs as it is; downloaded in a browser, macOS asks before running it, and Windows may warn.

## Status

The latest release is 0.2.0: binaries for Windows, macOS and Linux, Homebrew and Scoop. It adds `petiole help` for one command, `petiole help measure`, and `commands.json` in each release: the commands, their flags, the exit codes and the table's columns with their units, for a script or the docs to read. `winget` is to come: the package waits for its review.

Every change is tested on Windows, macOS and Linux, the system's credential store included. The live view and the prompt for the key are the newest part on macOS and Windows: if the view does not look right in your terminal, `petiole measure --plain` gives plain lines, and `petiole login --with-key < key.txt` takes the key without the prompt. Either way, [tell us](#issues).

## Commands

| Command | What it does |
| --- | --- |
| `petiole` | In a terminal, in a folder of photos: the live view. It checks the folder and shows what it would send; Enter sends it, and the run is followed as it goes. Outside a terminal, or before `petiole login`, it says what petiole does. |
| `petiole login` | Asks for an API key, checks it with one call to the API, and keeps it on this computer. A key the API does not accept is not kept. |
| `petiole login --with-key` | The same, reading the key from standard input: `petiole login --with-key < key.txt`. |
| `petiole measure [folder or photo]` | Measures the photos of the folder it is run in, or of the one given, and of the folders inside it; or one photo. In a terminal it is the live view, which starts at once and leaves at the end; `--plain`, or an output that is no terminal, gives a line a photo. `--dry-run` checks and sends nothing; `--limit n` sends at most n; `--again` sends again the photos a batch's stop kept from running; `--daily-limit n` is the photos your organisation's batches may start a day, if it is not 5,000. |
| `petiole status [folder]` | Says which key is kept and which workflows it may use; in a folder that was measured, or the one given, where its photos stand and each of its runs: its batches, the newest first, by id, with their counts, and the photos sent alone. A folder inside a measured one is part of it. `--json` for a script. |
| `petiole open [folder]` | Opens the folder of results, `Petiole/`, of the measured folder it is run in, or of the one given, in the system's file manager. |
| `petiole logout` | Removes the key from this computer. |
| `petiole version` | Prints the version. |

Exit codes: `0` done, `1` it could not and said why, `2` the command line itself is wrong.

## Your key

A key is made on the [Keys page](https://platform.petiole.pro/keys) of the platform, and starts with `ptl_live_`.

- **Where it is kept.** In the system's credential store: the Keychain on macOS, the Credential Manager on Windows, the Secret Service (GNOME Keyring, KWallet) on Linux. On a computer with none, such as a server, it goes to `credentials.json` in your configuration folder (`~/.config/petiole` on Linux), which only you can read.
- **What is shown.** Never the key: its kind and its last four characters, as the Keys page shows it.
- **Where it is sent.** To `https://api.petiole.pro` only, in the `Authorization` header.
- **In a script or a CI job.** Set `PETIOLE_API_KEY`. It is used as it is and kept nowhere; `petiole login` is not needed.
- **Signing out is not revoking.** `petiole logout` removes the key from this computer. To end a key, revoke it on the Keys page.

`petiole status` cannot say which organisation a key belongs to: the API does not tell a key that yet.

## The live view

`petiole` alone, in a terminal, in a folder of photos:

```
petiole  leaf_area_v1 · /home/me/trial-2026-05
100 photos to send · 1 not sent (f says why) · 2 other files
Today, UTC: 12 analyses made, of the 5,000 batch photos a day, 4,988 left

61 measured  1 not measured  8 under way  30 waiting   3:12 · 19 a minute
  ●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●●-●◦◦◦○○○○○······························
● measured  - not measured  × failed  ○ under way  · waiting

Photos
  ◦ plot 2/IMG_0063.jpg  running: step 3 of 5 (0:14)
  ○ plot 2/IMG_0066.jpg  queued (0:06)
  ● plot 2/IMG_0062.jpg  measured: 2 leaves, 61.4 cm²
  - plot 2/IMG_0061.jpg  not measured: The photo does not show the calibration pad (no_markers)
Table  the last 4 rows of results.csv
  file                 leaf   area cm²  perimeter cm  scale px/cm
  plot 2/IMG_0060.jpg     1      30.20         22.10       201.33
  plot 2/IMG_0062.jpg     1      30.20         22.10       201.33
  plot 2/IMG_0062.jpg     2      31.20         23.00       201.33
Sending 100 photos in 1 batch of leaf_area_v1; the platform runs them, 10 at a time, whether this goes on or not.
q stop   f what was not measured   o open the folder of results
```

- **The check first.** Nothing is sent until Enter; q leaves without sending.
- **The run as it goes.** A mark a photo, in the folder's order, so a run of hundreds is seen whole; the totals and the pace; a line a photo under way, then the latest to end; and the table's rows as they arrive. A folder too large for a mark each has a bar instead. The view always fits the terminal, whatever its size.
- **Keys.** `q` stops the run: what was measured is kept, written to the table, and the analyses sent go on running on the platform for the next run to follow; `q` again, once the run is done, leaves. `f` shows what was not measured, and why. `o` opens the folder of results.
- **After.** Once the terminal is given back, the run is said in plain lines, as `petiole measure --plain` says it, so it stays in the terminal's history.
- `NO_COLOR` leaves out the colours. A terminal that is `TERM=dumb`, or whose input or output is redirected, gets the plain lines.

## Measuring a folder

- **What is sent.** Every JPEG and PNG of the folder and of the folders inside it, up to 20 MB, as `leaf_area_v1` takes them; the type is told by the file's first bytes, as the API tells it, not by its name. Hidden files and folders, and every folder named `Petiole`, are left out. What is not sent is listed with why: an HEIC, a photo too large, a file named `.jpg` that is no image.
- **How.** In batches of up to 1,000 photos, a folder of more as several: a batch is made with each photo's path inside the folder as its name, its photos are put straight to their uploads, and it is started. The platform then runs it, 10 photos at a time, whether the command goes on following it or the terminal is closed; `petiole status` in the folder says where it stands, and the next `petiole measure` follows it and reads its results. A run stopped while its photos are being put leaves its batch to the next, which puts the rest and starts it. A batch's photos take no place in the day's 500 analyses nor in the 10 that may run at once. The command keeps to 50 requests a minute, of the 60 an organisation's keys and users share, and a batch is made with an `Idempotency-Key` of its photos and their attempts, so a repeat makes no second batch.
- **A batch that stops.** When more than half of the first 50 photos of a batch cannot be measured, as when they do not show the calibration pad, the batch stops, and the photos after them are not run and cost nothing. They are not sent again by the next run, which would stop the same way, until `petiole measure --again` asks for them.
- **The day's limit.** An organisation's batches may start 5,000 photos a day, UTC, unless it was raised. A key can read its own analyses of today, not its organisation's limit nor what its other keys used, so the check counts the key's own against 5,000, or the number `--daily-limit` gives, and sends only what is left; the rest wait for the next day. A batch that cannot start because the day's are used up waits, its photos put, for the next run to start it within a day of its making.
- **An API without batches** takes each photo as an analysis of its own, up to 8 at once of the 10 an organisation may have, within its 500 analyses a day; each with an `Idempotency-Key` of its path, its content and its attempt.
- **What is recorded.** `Petiole/sent.json` beside the photos: each photo's content digest, its analysis and how it ended. The next run sends the new photos, those changed since, and those whose analysis failed; it follows the analyses still running, and leaves alone what was measured, or ended without a measurement, as a photo without the calibration pad does. The record is the one Petiole's earlier folder runner, `measure_folder.py`, keeps, so a folder it measured goes on here.
- **What is written.** `Petiole/results.csv`, whole, after every run: a row a leaf, the file's path first, then the leaf's number on the photo, its area in cm², its perimeter in cm, the photo's scale in pixels to the cm, the detection's confidence, `measured`, and the analysis; and a row for every photo or image not measured, `not_measured` with why, such as `no_markers: The photo does not show the calibration pad.` The scale is derived: the square root of the leaf's outline in the photo's pixels over its area in cm². `Petiole/marked/` holds each measured photo the right way up, at most 2,000 pixels a side, with each leaf outlined and numbered as in the table. The last line of a run says how many photos were measured, how many not, and why.
- **The results.** Each is read as its analysis ends, and its leaves are kept in the record, so the table is written again without asking the API, which keeps a result 30 days. A marked photo deleted is drawn again by the next run while its result is kept.
- **Stopping.** Ctrl-C stops the sending. The analyses already sent go on running on the platform, and the next run follows them.
- **Exit codes.** `0` when every photo sent has ended, measured or not; `1` when some failed, were not sent, still run, or their result could not be read.

## Issues

Something wrong, or missing? [Open an issue](https://github.com/petiolepro/petiole-cli/issues) with what you ran, what it said, and your system. Leave your key out of it: its last four characters, as `petiole status` shows them, are enough. A security problem goes to us [privately](https://petiole.pro/company/contact/), not in an issue.

The command line is made by the Petiole team, and pull requests are not taken: an issue is the way to tell us.

## Licence

MIT. See [LICENSE](LICENSE).
