# gitts

Fast GitHub notifications for your Linux desktop: a small daemon, CLI, and TUI.

**Status:** pre-release (under active development; interfaces may change).

## What it does

- Polls GitHub notifications (and watched PR/issue/discussion sources) on an interval.
- Shows desktop notifications (D-Bus freedesktop backend, with `notify-send` fallback).
- Stores state locally in SQLite.
- Provides CLI commands for listing/refreshing and (in progress) managing notifications.

Notifications respect your desktop's Do Not Disturb because gitts just sends them through your notification server. The chime is played by gitts itself; set `sound.enabled = false` if you don't want it while DND is on.

## Build

Requires Go (see `go.mod` for the version).

```sh
make build
# or
CGO_ENABLED=0 go build -trimpath -o bin/gitts ./cmd/gitts
```

## Quick check

```sh
./bin/gitts --help
./bin/gitts config check
./bin/gitts refresh
./bin/gitts list
```

`gitts doctor` is planned (not implemented yet).

## Development

```sh
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race -count=1 ./...
```

See [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).
