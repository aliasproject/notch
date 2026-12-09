# Notch: rules for agents

Notch is a time tracker with a terminal UI and a CLI over one SQLite database. Agents drive it through the CLI, so the CLI has to do everything the TUI does.

## Every TUI action has a CLI command with -json

- A new TUI key that does something needs a CLI command with `-json`, and an end-to-end test of that command.
- List the key in `KeyGroups()` (`internal/ui/views/keys.go`) with its command, or `views.NavOnly` if it only moves around the TUI. `TestKeySheetHasCLI` (`cli_coverage_test.go`) fails if the command is missing, has no `-json`, or lacks a flag the table names.
- Write commands print what they changed with `-json`, in the shape of the matching list command (`start`, `stop`, `delete` and `edit` print entries like `entries -json`).

## Tests never touch the real database

- CLI tests run the test binary as notch (`NOTCH_TEST_CLI=1`) on a scratch database in `t.TempDir()` (`NOTCH_DB`). See `notchCLI` in `cli_edit_test.go` and `notchAt` in `cli_clock_test.go`.
- Never run notch, or a test, against `~/.local/share/notch/notch.db`. When you try the CLI by hand, set `NOTCH_DB` to a scratch file first.
- When a test depends on the time, fix it: `ALIAS_FAKE_NOW=<RFC 3339>` (with `NOTCH_TEST_CLI=1` and `NOTCH_DB` set) fixes the time for the CLI, the database and the TUI. Each command sees the time it's run with. Add `TZ=UTC` when a test depends on local dates.
- `notch seed --sample` fills an empty scratch database with the sample data the render tests use.
- Read the time through `internal/clock` (`clock.Now`, `clock.Since`), never `time.Now`. `TestOnlyClockReadsTheTime` fails otherwise.

## CI

- The repo is public. CI runs on GitHub-hosted runners (`ubuntu-latest`) only, never self-hosted ones.
- CI runs gofmt, `go vet ./...`, `go test ./...` and the WCAG token check (`go run ./design/build -check`). Run all four before pushing.
