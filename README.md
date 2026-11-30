# petiole

The command line of the [Petiole API](https://platform.petiole.pro/docs/en/home): measure plants in photos from a terminal.

It keeps your API key, and measures the leaf area in a folder of photos: it checks the folder, sends each photo as an analysis of `leaf_area_v1`, follows each to its end, and writes beside the photos a table of their leaves and the photos with their leaves drawn. What was sent is recorded, so the next run sends only what is new. What comes next is in [docs/tickets.md](docs/tickets.md).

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
Today, UTC, this key has made 12 of the 500 analyses a day it may make (the platform's default), so 488 are left.
Sending 100 photos as analyses of leaf_area_v1, up to 8 at a time.
[  1/100]  plot 1/IMG_0003.jpg  measured: 2 leaves, 61.4 cm²
[  2/100]  plot 1/IMG_0001.jpg  not measured: The photo does not show the calibration pad (no_markers)
…
Done: 100 sent; 99 measured, 1 not measured.
What was sent is recorded in /home/me/trial-2026-05/Petiole/sent.json, so the next run sends only what is new.
The leaves are drawn on the photos in /home/me/trial-2026-05/Petiole/marked.
/home/me/trial-2026-05/Petiole/results.csv: 99 photos measured, 187 leaves; 2 not measured: 1 image_type_not_allowed, 1 no_markers.
```

## Install

There is no release yet. With [Go](https://go.dev/dl/) 1.27 or later:

```
go install github.com/petiolepro/petiole-cli/cmd/petiole@latest
```

One binary, for Windows, macOS and Linux.

## Commands

| Command | What it does |
| --- | --- |
| `petiole login` | Asks for an API key, checks it with one call to the API, and keeps it on this computer. A key the API does not accept is not kept. |
| `petiole login --with-key` | The same, reading the key from standard input: `petiole login --with-key < key.txt`. |
| `petiole measure [folder or photo]` | Measures the photos of the folder it is run in, or of the one given, and of the folders inside it; or one photo. `--dry-run` checks and sends nothing; `--limit n` sends at most n; `--daily-limit n` is your organisation's analyses a day, if it is not 500. |
| `petiole status` | Says which key is kept and which workflows it may use. `--json` for a script. |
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

## Measuring a folder

- **What is sent.** Every JPEG and PNG of the folder and of the folders inside it, up to 20 MB, as `leaf_area_v1` takes them; the type is told by the file's first bytes, as the API tells it, not by its name. Hidden files and folders, and every folder named `Petiole`, are left out. What is not sent is listed with why: an HEIC, a photo too large, a file named `.jpg` that is no image.
- **How.** Each photo is an analysis of its own, sent in the request with its path inside the folder as the analysis's metadata. Up to 8 run at once, of the 10 an organisation may have, and the command keeps to 50 requests a minute, of the 60 an organisation's keys and users share. A photo is sent with an `Idempotency-Key` made of its path, its content and its attempt, so a send repeated after a network failure or an interrupted run makes no second analysis.
- **The day's limit.** An organisation may make 500 analyses a day, UTC, unless it was raised. A key can read its own analyses of today, not its organisation's limit nor what its other keys used, so the check counts the key's own against 500, or the number `--daily-limit` gives, and sends only what is left; the rest wait for the next day. If the organisation's analyses run out during the run, the sending stops and the rest wait as well.
- **What is recorded.** `Petiole/sent.json` beside the photos: each photo's content digest, its analysis and how it ended. The next run sends the new photos, those changed since, and those whose analysis failed; it follows the analyses still running, and leaves alone what was measured, or ended without a measurement, as a photo without the calibration pad does. The record is the folder runner's (`scripts/measure_folder.py` of the first bet), so a folder it measured goes on here.
- **What is written.** `Petiole/results.csv`, whole, after every run: a row a leaf, the file's path first, then the leaf's number on the photo, its area in cm², its perimeter in cm, the photo's scale in pixels to the cm, the detection's confidence, `measured`, and the analysis; and a row for every photo or image not measured, `not_measured` with why, such as `no_markers: The photo does not show the calibration pad.` The scale is derived: the square root of the leaf's outline in the photo's pixels over its area in cm². `Petiole/marked/` holds each measured photo the right way up, at most 2,000 pixels a side, with each leaf outlined and numbered as in the table. The last line of a run says how many photos were measured, how many not, and why.
- **The results.** Each is read as its analysis ends, and its leaves are kept in the record, so the table is written again without asking the API, which keeps a result 30 days. A marked photo deleted is drawn again by the next run while its result is kept.
- **Stopping.** Ctrl-C stops the sending. The analyses already sent go on running on the platform, and the next run follows them.
- **Exit codes.** `0` when every photo sent has ended, measured or not; `1` when some failed, were not sent, still run, or their result could not be read.

## Development

```
go test ./...
go vet ./...
go build ./cmd/petiole
```

- `internal/api` is the part of the API the command calls, written by hand over `net/http`. `internal/api/openapi.yaml` is the API's public description at the release it was written for, and `contract_test.go` checks every path, parameter and field the client uses against it. To move to a newer release, replace the file and run the tests.
- `internal/credentials` keeps the key.
- `internal/folder` is a folder of photos: the check of its files, the record of what was sent, the plan of what to send now, the table and the marked photos. It decodes, turns, shrinks and draws on the photos with the standard library alone.
- `internal/run` sends the photos, follows their analyses to the end and reads their results, writing each change to the record.
- `internal/cli/testdata/fixtures` is a folder of six files, with the results the fake API gives them (`fixtures.json`) and the table they must give (`fixtures-expected.csv`), worked out by hand.
- `internal/cli` is the commands; everything they touch comes in through `cli.Env`, so they are tested without a terminal, a network or a keychain.
- `PETIOLE_API_URL` points the command at a mock of the API on this computer (`http://127.0.0.1:<port>`). A key is sent over `https` only, or to this computer itself.
- `cmd/petiole/main_test.go` runs the binary itself, `login`, `status` and `logout`, against such a mock and with the system's real credential store. It writes to that store, so it is skipped unless `PETIOLE_TEST_SYSTEM_STORE` names where the key should go: `PETIOLE_TEST_SYSTEM_STORE=keychain go test ./cmd/petiole`, or `=file` on a computer with no store. The key is kept under the mock's address, never production's, and removed at the end. The CI runs it on Windows, macOS and Linux.

## Licence

MIT. See [LICENSE](LICENSE).
