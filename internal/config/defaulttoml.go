package config

// DefaultTOML is the fully commented file written by `gitts config init`.
// It must stay in sync with Defaults(): TestDefaultTOMLMatchesDefaults
// decodes it into a zero Config and compares, so a drift fails the build.
const DefaultTOML = `# gitts configuration.
# Every value below is the default; the file is optional entirely.
# Reload: the daemon watches this file (fsnotify) and also accepts SIGHUP.

[github]
host = "github.com"          # GitHub Enterprise host, bare (no https://), or github.com

[poll]
min_interval = 60            # inbox poll floor in seconds; never below GitHub's X-Poll-Interval
slow_interval = 300          # my PRs / issues / discussions / review requests, in seconds

[notify]
enabled = true
backend = "auto"             # auto | dbus | notify-send
max_individual = 4           # more new items than this in one poll -> one summary card
timeout_ms = 15000           # expiry for normal notifications
open_marks_read = true       # clicking "Open" also marks the thread read
replace_existing = true      # update a visible notification instead of stacking a new one
priority_reasons = ["review_requested", "mention", "team_mention", "assign", "ci_failed", "changes_requested"]
quiet_hours = ""             # e.g. "23:00-07:00" (empty disables)
extra_hints = {}             # optional server-specific D-Bus hints, e.g. { key = "value" }

[sound]
enabled = true
volume = 25                  # 0-100; the default chime is synthesised, keep it low
file = ""                    # optional path to a .wav/.ogg/.mp3 override
command = ""                  # player override; empty means pw-play, paplay, aplay

[icons]
mode = "image"               # image | nerd | none
file = ""                    # optional icon override (stored content-hashed)
tui = "nerd"                 # nerd | unicode | ascii
padding = 2                  # spaces after every glyph (Nerd glyphs paint over their neighbour)

[open]
command = ""                 # default: xdg-open (then gio open, then sensible-browser)
terminal_command = ""        # "Open gitts" summary action; else $TERMINAL / xdg-terminal-exec / common terminals; else web inbox

[filters]
mute_repos = []              # globs, e.g. "someorg/noisy-*"
mute_reasons = []
mute_authors = ["dependabot[bot]"]   # still stored, just never notified

[tui]
preview = "right"            # right | bottom | off
default_tab = "inbox"        # inbox | reviews | prs | issues | discussions | done
density = "comfortable"      # comfortable | compact
selection = "bar"            # bar | reverse | bg
theme = "ansi"               # ansi | catppuccin-mocha | tokyo-night | gruvbox-dark | nord
# colors = { accent = "4" }  # per-role overrides (hex or ansi index)

# Optional rule engine; first match wins. Uncomment to use (milestone M6):
#
# [[rules]]
# match = { repo = "atif-1402/*", reason = "mention" }
# action = { priority = "high", sound = "default", sticky = true }
`
