# petiole

The command line of the [Petiole API](https://platform.petiole.pro/docs/en/home): measure plants in photos from a terminal.

This is its first version. It keeps your API key and checks it. Measuring a folder of photos comes next ([docs/tickets.md](docs/tickets.md)).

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

## Development

```
go test ./...
go vet ./...
go build ./cmd/petiole
```

- `internal/api` is the part of the API the command calls, written by hand over `net/http`. `internal/api/openapi.yaml` is the API's public description at the release it was written for, and `contract_test.go` checks every path, parameter and field the client uses against it. To move to a newer release, replace the file and run the tests.
- `internal/credentials` keeps the key.
- `internal/cli` is the commands; everything they touch comes in through `cli.Env`, so they are tested without a terminal, a network or a keychain.
- `PETIOLE_API_URL` points the command at a mock of the API on this computer (`http://127.0.0.1:<port>`). A key is sent over `https` only, or to this computer itself.
- `cmd/petiole/main_test.go` runs the binary itself, `login`, `status` and `logout`, against such a mock and with the system's real credential store. It writes to that store, so it is skipped unless `PETIOLE_TEST_SYSTEM_STORE` names where the key should go: `PETIOLE_TEST_SYSTEM_STORE=keychain go test ./cmd/petiole`, or `=file` on a computer with no store. The key is kept under the mock's address, never production's, and removed at the end. The CI runs it on Windows, macOS and Linux.

## Licence

MIT. See [LICENSE](LICENSE).
