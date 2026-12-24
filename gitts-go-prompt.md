# PROJECT BRIEF: `gitts` — a fast, good-looking GitHub notification daemon + CLI + TUI, written in Go

You are the implementer. I (the architect) designed this; you build it. Read this whole document before writing any code. Work in milestones (section 14), and do not move to the next milestone until the current one builds, passes `go vet`, passes tests, and meets its acceptance criteria. Never claim something works unless you actually ran it. If a library API differs from what you expect, read the real docs with `go doc` or the module source. Do not guess APIs from memory, versions have changed.

## 1. What gitts is

One static Go binary called `gitts` that does three jobs:

1. **Daemon** (`gitts daemon`, run by a systemd user service): polls GitHub, detects what's new, and sends desktop notifications with a distinct sound, a custom icon, and clickable actions (**Open**, **Mark read**).
2. **CLI**: scriptable commands (`list`, `count`, `open`, `read`, `done`, `doctor`, `test`, `install`, ...) with `--json` output, plus a Waybar-friendly output mode.
3. **TUI**: a polished Bubble Tea dashboard (the default when you run `gitts` with no arguments) to browse, filter, open, and triage notifications, plus my PRs, issues, and discussions.

This replaces an existing Bash script of the same name (a `gh` + `jq` + `fzf` script run as `~/.local/bin/gitts`, with a systemd user service `gitts.service`). The Go version must install over it cleanly (same binary path, same unit name) and be better in every way: faster, more reliable, nicer UI, no per-notification background process hacks.

### The user and the environment (design for this)

- Arch Linux with **Omarchy** (Hyprland, Wayland), a systemd user session, a Nerd Font installed, and `gh` already logged in.
- The notification daemon is **Omarchy's built-in shell notification server** (a Quickshell-based implementation of `org.freedesktop.Notifications`). It supports actions: the action with key `default` runs when the card is clicked, and other actions render as buttons. It honours `image-path`, and it respects Do Not Disturb for normal apps. Don't hardcode Omarchy, though. Talk plain freedesktop D-Bus so mako, dunst and swaync work too.
- The machine is a low-end laptop (Intel integrated graphics). Idle CPU must be about 0%, daemon RSS under about 30 MB, and TUI startup under about 100 ms to first paint.
- The user is a self-taught dev who wants this to be a real, publishable open-source project. Code quality, README, and packaging matter.

## 2. Hard requirements and non-negotiables

- Go (latest stable; check `go version`). `CGO_ENABLED=0` must work, so no cgo dependencies. Single static binary, with linux/amd64 and linux/arm64 builds.
- Module path: `github.com/atif-1402/gitts`.
- **No shelling out to `gh`, `jq`, `fzf`, or `notify-send` for core functionality.** Auth, HTTP, JSON, D-Bus, and the UI are all native Go. The only allowed external executables are: the URL opener, an audio player, `systemd-run`/`systemctl`/`journalctl` (install/status/logs only), the clipboard helper, and `omarchy-shell` (optional DND check). Each is optional and detected at runtime.
- **Security (this has already bitten the Bash version, so be strict):**
  - Titles, usernames, and comment bodies come from strangers. Strip all control characters and ANSI/OSC escape sequences from every GitHub-sourced string before it reaches the terminal. Escape `& < >` before putting text in a notification body (servers parse it as markup).
  - Never build shell command lines from GitHub data. Use `exec.Command` with an argv slice only.
  - Only open URLs whose scheme is `https` and whose host is `github.com` or the configured GHE host(s). Refuse everything else.
  - Never log tokens. Redact `Authorization` in debug logs.
- **No blocking in the Bubble Tea `Update`/`View`.** All I/O happens in `tea.Cmd`s. Never leak goroutines. Use `context` everywhere and cancel on shutdown.
- No notification-waiter processes. Actions are handled by one long-lived D-Bus connection listening for `ActionInvoked` and `NotificationClosed` signals (section 6).

## 3. Honest facts about GitHub (build around these, don't fight them)

- There is **no push API** for a user's notification inbox. The only mechanism is polling `GET /notifications`. GitHub returns an `X-Poll-Interval` header (normally 60) saying how often you may poll. **Honour it.** Never poll faster than the header says. "Fast" here means: conditional requests (`If-Modified-Since` and/or `If-None-Match`; a 304 is free and does not count against the rate limit), parallel fetching, instant UI from a local cache, and notifying within seconds of the poll that sees the change. Do not promise or implement fake "real-time".
- Therefore the TUI must feel instant by reading the local store first, then refreshing in the background. It never waits on the network to draw.
- `GET /notifications` is paginated (`per_page` max 50). Follow `Link: rel="next"` when needed, with a sane cap.
- Rate limits: respect `Retry-After`, `X-RateLimit-Remaining`, and `X-RateLimit-Reset`. On 403/429, back off until reset. On network errors, use exponential backoff with jitter (cap about 5 min). Never crash-loop.
- Notification `subject.url` is an **API** URL, not a web URL. Section 7 specifies the mapping.

## 4. Libraries (verify each exists and compiles before committing to it)

- **Bubble Tea**: check whether Bubble Tea **v2** is stable (`go list -m -versions charm.land/bubbletea/v2` and the Charm docs). If stable, use v2 with matching Lip Gloss v2 and Bubbles v2. Otherwise use v1 (`github.com/charmbracelet/bubbletea`, `lipgloss`, `bubbles`). Keep all Charm modules on one matching generation. The v1 and v2 APIs differ, so read the real docs.
- Also `glamour` (markdown preview rendering) and `sahilm/fuzzy` (filtering). Bubbles components: `key`, `help`, `viewport`, `textinput`, `spinner` (use `list` only if it doesn't fight the custom layout below; a hand-rolled list is fine and probably better).
- **CLI**: `spf13/cobra`.
- **GitHub auth and HTTP**: `github.com/cli/go-gh/v2` for auth (it reads `gh`'s token and keyring, honours `GH_TOKEN`/`GITHUB_TOKEN`, and supports GitHub Enterprise hosts). Use its REST client's raw `Request` so you control headers and see response headers (ETag, Last-Modified, X-Poll-Interval, rate limit), and its GraphQL client for section 5. Do not use a heavy full-API SDK; define small structs for just the fields needed.
- **D-Bus**: `github.com/godbus/dbus/v5`.
- **Config**: TOML via `github.com/pelletier/go-toml/v2`. Use `fsnotify` for hot reload.
- **State**: SQLite through `modernc.org/sqlite` (pure Go) in WAL mode, so the daemon and TUI can share it safely. Wrap it in a small `store` package with migrations.
- **systemd**: `github.com/coreos/go-systemd/v22/daemon` for `sd_notify` (READY and WATCHDOG). It must degrade gracefully when not under systemd.
- Logging: stdlib `log/slog` (text handler to stderr so journald captures it, JSON optional).
- Tests: stdlib `testing`, `httptest`, and `github.com/charmbracelet/x/exp/teatest` (golden TUI tests) if available for the chosen Bubble Tea generation.

## 5. Data sources (what gitts watches)

Normalise everything into one internal type, for example:

```go
type Item struct {
    Key       string    // stable dedupe key
    Source    Source    // Inbox | MyPR | MyIssue | MyDiscussion | ReviewRequest
    ThreadID  string    // notification thread id, empty for non-inbox items
    Kind      Kind      // PullRequest, Issue, Discussion, Release, Commit, CheckSuite, Invitation, SecurityAlert, Other
    Repo      string    // owner/name
    Number    int
    Title     string    // sanitised
    Reason    string    // mention, review_requested, assign, author, comment, subscribed, state_change, ci_activity, ...
    State     string    // open, closed, merged, draft, answered, ...
    Actor     string
    WebURL    string    // resolved or lazily resolvable
    APIURL    string
    UpdatedAt time.Time
    Unread    bool
}
```

Sources:

1. **Inbox**: `GET /notifications` (unread by default; the TUI can also show `all=true` read items from the local history). This is the polled-every-`X-Poll-Interval` source and it drives notifications.
2. **My PRs** (slower cadence, default 5 min, configurable): one GraphQL query for the viewer's open and recently-updated PRs (state, `isDraft`, `reviewDecision`, `statusCheckRollup.state`, `mergeable`, comment count, `updatedAt`, repo, number, URL). Detect **transitions** against the stored baseline and notify on: merged, closed, reopened, review approved / changes requested, **CI turned red**, **CI turned green** (after having been red or pending), and merge-conflict appeared. Keep GraphQL cost low: one aliased query, small `first:` limits.
3. **My issues**: the same transition approach (closed, reopened).
4. **My discussions**: answered/unanswered transitions (GraphQL `search(type: DISCUSSION)`).
5. **Review requests for me**: `is:open is:pr review-requested:@me` via GraphQL search. This powers a dedicated "Review requests" tab, and these are high priority.

First run for any source must establish a **quiet baseline** (store everything, notify nothing). A fetch failure must never mark the baseline as initialised (the Bash version flooded notifications after a failed first fetch; don't repeat that). Only replace a source's cache after a fully successful fetch.

## 6. Notifications (the part that must feel great)

Use the **freedesktop D-Bus API directly** on the session bus:

- Call `org.freedesktop.Notifications.Notify` with: `app_name="gitts"`, `app_icon` (path to the embedded-then-extracted icon), `replaces_id` (see below), summary and body, **actions** `["default","Open","read","Mark read"]` (and optionally `"done","Done"`), and hints: `urgency`, `image-path`, `desktop-entry="gitts"`, `category="im.received"` or similar, `x-gitts-key` (ignored by servers but handy). Use `expire_timeout` about 15–20 s for normal items, and for high priority items (review requests, mentions of me, CI failures on my PRs) use urgency normal with a longer timeout (or `resident`/sticky per config).
- Query `GetCapabilities` once. If `actions` is missing, don't send actions (fall back to a plain notification, where clicking can't do anything). If `body-markup` is missing, send plain text.
- Keep one long-lived connection with a goroutine matching `ActionInvoked(id, key)` and `NotificationClosed(id, reason)`. Keep a map `notificationID -> item` (bounded, with TTL cleanup, mutex-protected). On `default`/`open`: resolve the final URL (section 7), open it, and, if `open_marks_read` is true (the default), mark the thread read. On `read`: mark read. On `done`: mark done.
- **Update instead of stack**: if a new event arrives for an item that already has a visible notification (same repo + number), pass its old `replaces_id` so the card updates in place rather than piling up.
- **Burst handling**: if more than N (default 4) new items arrive in one poll, send one summary notification ("7 new GitHub notifications") with an **Open gitts** action (launch the configured terminal + `gitts`; configurable command) and **Open inbox** (github.com/notifications) instead of 7 cards. Always still record each item in the store.
- **Sound**: one distinct, pleasant 3-note chime, played by the daemon (not the notification server), once per batch. Synthesise the WAV in Go at startup (pure sine plus a little 2nd harmonic with exponential decay, 44.1 kHz, 16-bit mono) so the volume is a real config value, `volume = 0..100`, and the **default must be low (around 25)**; the previous version was far too loud at full scale. Allow `sound.file = "/path/to.wav|ogg|mp3"` to override, and `sound.enabled`. Play with the first available of `pw-play`, `paplay`, `aplay` (or a configured command), as a detached, time-limited process. Optionally use different chimes per priority class. Skip the sound when Do Not Disturb is on: if `omarchy-shell` exists, run `omarchy-shell notifications isDnd` (2 s timeout; output `on` means DND). Also allow `sound.respect_dnd = true/false`.
- **Icon**: embed (`go:embed`) a clean SVG app icon (a green bell with a small orange dot, on a dark rounded square; draw it yourself) and extract it to `$XDG_STATE_HOME/gitts/icon.svg` if missing. Users may override with `icons.file`. Because notification servers cache images by path, **write the icon under a content-hashed filename** (`icon-<hash>.svg`) so a user changing it actually takes effect. Per-kind glyph icons (Nerd Font) are an *optional* mode: `icons.mode = "image" | "nerd" | "none"`, and the default is `"image"`. In `nerd` mode, add the hint `omarchy-glyph` with an Octicons codepoint per kind (PR f407, merged f419, issue f41b, discussion f442, release f412, commit f417, bell f49a) and omit the image.
- Titles: summary `owner/repo`, body `<kind> · <reason>: <title>` (escaped). For my-PR transitions: `PR #12 merged: <title>`, `CI failed on #12: <title>`.
- Respect `quiet_hours` and per-rule mutes (section 9).

## 7. Deep links (click opens the exact thing)

Implement `resolveWebURL(item)` as a pure, heavily unit-tested function plus a lazy network-resolving fallback:

- PullRequest / Issue / Commit: convert `https://api.github.com/repos/o/r/pulls/N` to `https://github.com/o/r/pull/N` (same for issues; `/commits/SHA` to `/commit/SHA`). Honour GHE API hosts (`https://host/api/v3/...` to `https://host/...`).
- If `latest_comment_url` is an issue comment (`.../issues/comments/ID`) **and** the reason is one of mention/comment/author/subscribed, append `#issuecomment-ID`. For PR review comments (`.../pulls/comments/ID`), append `#discussion_r<ID>`. Otherwise, link to the thread top.
- Release: the API URL points at a release id, so resolve `html_url` via the API on click (cache the result).
- Discussion: `subject.url` is null for discussions. Resolve through GraphQL by repo + title (cache it); fall back to `https://github.com/<repo>/discussions?discussions_q=<urlencoded title>`.
- CheckSuite / workflow runs: link to `https://github.com/<repo>/actions` (try to parse a run id if available).
- RepositoryInvitation: `.../invitations`. RepositoryVulnerabilityAlert / security: `.../security`. Fallback for anything unknown: the repo home. Never produce an invalid URL.

## 8. CLI spec (cobra)

Global flags: `--json`, `--no-color` (also honour `NO_COLOR`), `--config <path>`, `-v/--verbose`. Exit codes: 0 ok, 1 error, 2 usage, 3 nothing found (where meaningful).

- `gitts` (no args, on a TTY) launches the TUI. If not on a TTY, print `list --plain`.
- `gitts list [--unread|--all] [--kind pr,issue,...] [--repo o/r] [--reason mention,...] [--source inbox|prs|issues|discussions|reviews] [--limit N] [--plain|--json]`: instant, from the store.
- `gitts count [--unread] [--kind ...]`: prints just a number (for status bars).
- `gitts waybar`: prints a single-line JSON `{"text": "", "tooltip": "...", "class": "unread|empty", "alt": "..."}` (Nerd Font bell glyph plus a count; tooltip lists the 10 newest). With `--follow`, keep the process alive and print a new line on every change (subscribe through the daemon socket). Document a Waybar module snippet in the README.
- `gitts watch [--json]`: stream events as they arrive (via the daemon socket), one per line.
- `gitts open <id|index|key> [--no-read]`, `gitts read <id|index|key>... [--all]`, `gitts done <id>...`, `gitts unsubscribe <id>`, `gitts snooze <id> <1h|3h|tomorrow|YYYY-MM-DD>`, `gitts refresh` (tell the daemon to poll now, else do a one-shot fetch).
- `gitts test [--kind pr|issue|discussion|release|ci|burst]`: fire sample notification(s) end-to-end with sound, icon, and working actions.
- `gitts doctor`: a clear checklist with pass/warn/fail and a fix hint for each: GitHub auth found and which host; token works and can read notifications (tell the user to run `gh auth refresh -s notifications` if the API says so); session bus reachable; notification server name/vendor/version and capabilities (`actions`, `body-markup`, `icon-static`); sound player found; opener found; DND detection works; Nerd Font hint (best-effort); systemd user session present; service installed/active; **old Bash version detected** (a script at the install path with a `#!/bin/bash` shebang, or an old unit with a different ExecStart); store path, schema version, and size; rate limit remaining.
- `gitts install [--now/--no-start]`: copy the running binary to `~/.local/bin/gitts` (if not already there), write `~/.config/systemd/user/gitts.service` (Type=notify, `After=graphical-session.target`, `PartOf=graphical-session.target`, `WantedBy=graphical-session.target`, `Restart=on-failure`, `RestartSec=10`, `WatchdogSec=120`, sensible hardening like `NoNewPrivileges=yes`), `daemon-reload`, `enable`, and **restart** (not only `--now`, so an old running instance is replaced). `gitts uninstall`, `gitts status` (unit state, unread count, last successful poll, next poll in, rate limit), `gitts logs [-f]` (wraps `journalctl --user -u gitts`).
- `gitts config init|path|edit|check`: `init` writes a fully commented default `config.toml`, `edit` opens it in `$EDITOR`, `check` validates and reports errors with line numbers.
- `gitts completion bash|zsh|fish`, `gitts version`.

## 9. Config (`~/.config/gitts/config.toml`, XDG-aware, hot-reloaded)

Everything has a sane default, so the config file is optional. Sketch (finalise the names yourself, but keep it this tidy):

```toml
[github]
host = "github.com"          # GHE host optional

[poll]
min_interval = 60            # never below GitHub's X-Poll-Interval
slow_interval = 300          # PR / issue / discussion / review-request sources

[notify]
enabled = true
max_individual = 4           # more than this in one poll -> one summary card
timeout_ms = 15000
open_marks_read = true
replace_existing = true
priority_reasons = ["review_requested", "mention", "team_mention", "assign"]
quiet_hours = ""             # e.g. "23:00-07:00"

[sound]
enabled = true
volume = 25                  # 0-100, synthesised default chime
file = ""
respect_dnd = true

[icons]
mode = "image"               # image | nerd | none
file = ""
tui = "nerd"                 # nerd | unicode | ascii

[open]
command = ""                 # default: omarchy-launch-browser, else xdg-open
terminal_command = ""        # used by the "Open gitts" action on summary cards

[filters]
mute_repos = []              # globs, e.g. "someorg/noisy-*"
mute_reasons = []
mute_authors = ["dependabot[bot]"]   # still stored, just never notified

[[rules]]                    # optional rule engine, first match wins
match = { repo = "atif-1402/*", reason = "mention" }
action = { priority = "high", sound = "default", sticky = true }

[tui]
preview = "right"            # right | bottom | off
default_tab = "inbox"
```

## 10. The TUI (Bubble Tea), the heart of the "make it good" request

Design principles: instant, keyboard-first but mouse-friendly, calm and dense, no layout jumping. **Use the terminal's own ANSI palette (colors 0–15) by default** so it automatically matches whatever Omarchy theme is active. Allow optional overrides in config. Adaptive truecolor is a bonus, not the default.

**Layout**
- Top bar: `gitts · @login` on the left, tab strip in the middle, status on the right: sync spinner or "synced 12s ago", countdown to next poll, rate limit remaining (dim), daemon indicator (● running / ○ not running), DND indicator.
- Tabs: **Inbox · Reviews · My PRs · Issues · Discussions · Done/History**. Each tab shows an unread count badge. `1`–`6` jump to a tab, `tab`/`shift+tab` cycle.
- Main list: hand-rolled, virtualised (only render visible rows), with a custom row renderer and aligned columns: unread dot, kind glyph (Nerd/unicode/ascii per config), state-coloured badge (open green, merged purple, closed red, draft grey, answered cyan), reason chip (mention/review/assigned/CI/...), `repo` (owner dimmed, name bold), the title (truncated with `…` using display-width-aware truncation; mind wide runes and emoji), and a relative age (`3m`, `2h`, `5d`). Selected row gets a clear highlight bar. High-priority reasons get a subtle marker.
- Preview pane (toggle with `p`; right or bottom depending on terminal width, and auto-hidden below about 100 columns): title, repo and number, state, reason, author, URL, labels (if known), and the most recent comment or PR body rendered through `glamour`, fetched lazily on selection (debounced about 150 ms, cached in the store, with a spinner). For PRs: review decision and CI rollup shown as clear one-line status. Everything sanitised.
- Bottom help bar from `bubbles/help` (short mode), `?` toggles the full help overlay.
- Toasts: transient one-line messages in the status area ("marked read", "opened in browser", errors).

**Keys** (all remappable later; document them): `j/k/↑/↓` move, `g/G` top/bottom, `ctrl+d/ctrl+u` half page, `enter`/`o` open (and mark read per config), `O` open without marking read, `r` toggle read/unread-aware "mark read", `d` mark done (remove from inbox), `D` mark all in the current view done (with confirm), `R` mark all read (with confirm), `u` unsubscribe from thread, `m` mute repo (adds to `filters.mute_repos` after confirm), `s` snooze (small popup: 1h / 3h / tomorrow), `space` toggle select, `v` select all visible, bulk actions apply to the selection, `y` copy URL (try `wl-copy`, then `xclip`, then OSC52), `/` fuzzy filter (live, highlight matches), `esc` clear filter/selection/close overlay, `ctrl+r` force refresh now, `p` toggle preview, `?` help, `q`/`ctrl+c` quit. Mouse: wheel scroll, click select, double-click open, click tabs.

**Behaviour**
- On start: render immediately from the store (target under 100 ms to first paint), then trigger a conditional refresh in the background.
- Live updates: connect to the daemon's unix socket (`$XDG_RUNTIME_DIR/gitts.sock`, newline-delimited JSON events) and apply changes as the daemon polls, without the TUI polling. If no daemon is running, the TUI polls on its own using the same logic and interval rules. Prevent two pollers fighting: take a file lock; the daemon wins.
- **Optimistic updates**: mark read/done updates the UI and store immediately, performs the API call in the background, and rolls back with an error toast on failure.
- Handle `tea.WindowSizeMsg` for every layout; verify it is usable at 60x15 and looks good at 200x50. No flicker. No panics on empty state. Show friendly empty states ("Inbox zero. Go touch grass.").
- First-run experience: if auth is missing, show a clear message with the exact fix command rather than a stack trace.

## 11. Architecture and package layout

```
cmd/gitts/main.go
internal/
  config/      # load, defaults, validate, watch
  ghapi/       # REST+GraphQL client wrapper, conditional requests, rate-limit + backoff, pagination
  model/       # Item, Kind, Source, enums
  urlmap/      # resolveWebURL + tests (pure)
  sanitize/    # strip control/ANSI, escape markup, width-aware truncate
  store/       # sqlite, migrations, queries, baselines
  poller/      # scheduling, diffing, transition detection, emits Events
  rules/       # filters, priority, quiet hours, dedupe
  notify/      # dbus client, action routing, replace-id map, sound, icon assets, fallback
  daemon/      # wires poller+notify+ipc, sd_notify, signals, hot reload
  ipc/         # unix socket server/client, event protocol
  actions/     # open/read/done/unsubscribe/snooze (shared by CLI, TUI, notify actions)
  tui/         # model, update, view, keymap, theme, components (tabs, list, preview, statusbar, popups)
  cli/         # cobra commands
  systemd/     # install/uninstall/status helpers
  doctor/      # checks
assets/        # icon.svg (embedded)
```

Keep the dependency direction clean (`tui` and `cli` depend on `actions`/`store`/`ipc`, never on each other). Define small interfaces at the boundaries (`GitHub`, `Notifier`, `Opener`, `Clock`) so everything is unit-testable with fakes. SQLite schema (suggested, adjust as needed): `items` (key PK, source, thread_id, kind, repo, number, title, reason, state, actor, web_url, api_url, updated_at, unread, done, snoozed_until, first_seen_at, last_notified_at), `baselines` (source PK, initialised_at, etag, last_modified, poll_interval), `state_snapshots` (key PK, state json, updated_at) for transition detection, `comments_cache`, and `meta` (schema_version). Use migrations from day one. Dedupe key for inbox notifications is `thread_id` plus `updated_at`. Bound growth (prune old read/done rows after about 90 days; cap history).

IPC protocol: newline-delimited JSON. Server to client events: `{"type":"items_changed",...}`, `{"type":"sync","status":"ok|error","at":...,"next":...,"rate":...}`, `{"type":"notified","key":...}`. Client to server: `refresh`, `ping`, `status`. Keep it tiny and versioned.

## 12. Reliability and quality bar

- Daemon must survive: no network at boot (retry with backoff), laptop suspend/resume (use a monotonic ticker, and on a large wall-clock jump trigger an immediate conditional poll), GitHub 5xx, expired token (log, `doctor`-style hint, back off, retry occasionally, notify the user once, not every poll), D-Bus server restart (reconnect with backoff), DB lock contention (WAL plus busy_timeout).
- Idle behaviour: sleep on timers/channels; no busy loops.
- `sd_notify` READY after the first successful init and WATCHDOG pings from the main loop.
- Graceful shutdown on SIGTERM/SIGINT: cancel context, flush the store, close the socket and D-Bus.
- SIGHUP and fsnotify trigger a config reload without dropping state.
- Single-instance lock for the daemon.
- Structured logs; `-v` for debug. A debug log of HTTP shows method, path, status, and conditional-hit/miss, never tokens.

## 13. Testing, tooling, packaging

- Unit tests (table-driven) for: `urlmap` (all kinds, GHE, comment anchors), `sanitize` (ANSI/OSC injection corpus, markup escaping, wide-rune truncation), rule engine, quiet hours, transition detection (PR open to merged, CI pending to failure to success, reopen), dedupe, backoff.
- A fake GitHub server (`httptest`) implementing: 200 with `Last-Modified`/`ETag`/`X-Poll-Interval`, 304 on conditional requests, pagination via `Link`, 403 rate limit with reset, and 5xx. Integration-test the poller against it, including the "failed first fetch must not baseline" case.
- A fake D-Bus notification server (or interface mock) to test action routing and `replaces_id`.
- TUI tests with `teatest`/golden files for the main states (empty, populated, filtered, narrow width, help overlay).
- `golangci-lint` config, `Makefile` or `justfile` (`build`, `test`, `lint`, `run`, `install`), GitHub Actions CI (build, vet, lint, test with `-race`), `goreleaser` config for linux amd64/arm64 tarballs plus checksums, and a PKGBUILD for an AUR `gitts-bin`/`gitts-git` package (this is an Arch/Omarchy tool).
- README with: a one-screen pitch, install (release binary, AUR, `go install`), a quickstart (`gitts doctor`, `gitts install`, `gitts test`), a config reference, a keybinding table, a Waybar snippet, FAQ ("why can't it be instant?", the polling facts above), troubleshooting (notification server quirks, auth scopes), and a note on migrating from the old Bash script. Add LICENSE (MIT) and a CHANGELOG.

## 14. Milestones (do them in order; commit after each with a clear message)

**M0 Scaffold.** Module, folder layout, cobra root, config loading with defaults, slog, Makefile, CI, lint config. Acceptance: `go build ./... && go vet ./... && go test ./...` pass; `gitts version` and `gitts config init/check` work.

**M1 Core.** `ghapi` (conditional requests, rate limit, backoff, pagination), `model`, `sanitize`, `urlmap`, `store`+migrations, inbox poller with diff and quiet baseline. Acceptance: tests against the fake server pass, including 304 handling and failed-first-fetch; `gitts list --json` shows real inbox data from the live API; `gitts count` works.

**M2 Daemon + notifications.** D-Bus notifier with actions and replace-id, sound synthesis and playback, embedded hashed icon, burst summarising, DND check, `sd_notify`, IPC socket, `gitts daemon`, `gitts test`. Acceptance: on the real machine, `gitts test` produces a chime, the icon, an **Open** button and a **Mark read** button that both work, and clicking the card opens the right URL; a real new notification triggers the same.

**M3 Other sources.** My PRs / issues / discussions / review requests via GraphQL with transition detection and the dedicated notifications for CI red/green, approvals, merges. Acceptance: unit tests for every transition; quiet baseline on first run.

**M4 CLI complete.** All commands in section 8 including `doctor`, `install/uninstall/status/logs`, `waybar`, `watch`, `snooze`, completions. Acceptance: `gitts doctor` gives a correct report on the real machine, and `gitts install` cleanly replaces the old Bash service.

**M5 TUI.** Everything in section 10. Acceptance: first paint under about 100 ms from cache; every listed key works; usable at 60x15; golden tests exist; live updates arrive from the daemon socket.

**M6 Polish and release.** Rule engine and hot reload, quiet hours, the nerd-glyph icon mode, README, goreleaser, PKGBUILD, CHANGELOG. Acceptance: a fresh `git clone` builds, tests pass with `-race`, and the README quickstart works verbatim.

## 15. Stretch ideas (only after M6; propose before building)

Pin/save items; snooze UI polish; `gitts watch owner/repo` to follow releases and CI on repos outside the inbox via the Events API with ETags; a compact "dashboard" subcommand for a tmux/Hyprland scratchpad; inline PR check-run details in the preview; per-repo sound/icon overrides; export/stats ("what did I get this week"); a self-update check.

## 16. How you should work

1. Start by reading this file fully, then post a short plan: library versions you verified (with the commands you ran), any deviations you propose and why, and the M0 and M1 task list. Do not ask me questions unless you are truly blocked. Make reasonable decisions and note them.
2. Work milestone by milestone. After each: run `gofmt`, `go vet`, the linter, and `go test -race ./...`, then show me the real output. Do not summarise from memory.
3. Prefer boring, readable, well-commented Go. Small functions, explicit errors with context (`fmt.Errorf("...: %w", err)`), no global mutable state, no `init()` magic.
4. Never invent library APIs. When unsure, read the source or run `go doc`.
5. If a requirement here conflicts with reality (an API that doesn't exist, a library that's unmaintained), say so plainly, pick the simplest correct alternative, and move on.
6. At the end of each milestone, list what is done, what is verified on real GitHub and a real desktop versus only in tests, and what is still open. Be honest about anything you could not test.
