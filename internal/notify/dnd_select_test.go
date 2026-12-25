package notify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDNDDetectorSelection(t *testing.T) {
	// Table-driven: fake runners/files only (no real desktop binaries).
	type tc struct {
		name       string
		server     string
		desktop    string
		look       LookPathFunc
		run        RunFunc
		read       func(string) ([]byte, error)
		stat       func(string) (os.FileInfo, error)
		quietPath  string
		wantState  string
		wantOn     bool
		wantSource string
		wantSkip   []string // detector names that must appear as skipped
		wantNoSkip []string // detector names that must NOT appear as skipped
	}

	lookNo := func(string) (string, error) { return "", errors.New("missing") }
	lookOnly := func(names ...string) LookPathFunc {
		set := map[string]bool{}
		for _, n := range names {
			set[n] = true
		}
		return func(name string) (string, error) {
			if set[name] {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("missing")
		}
	}

	tests := []tc{
		{
			name:    "quickshell server uses quickshell detector (not gnome) and reads quiet.json DND on",
			server:  "quickshell",
			desktop: "Hyprland",
			look:    lookNo, // no omarchy-shell, no gdbus, no gsettings
			run: func(_ context.Context, name string, _ ...string) ([]byte, error) {
				// gsettings must never be consulted on a quickshell server.
				if name == "gsettings" {
					return []byte("true\n"), nil // would mean DND off if wrongly consulted
				}
				return nil, errors.New("unexpected: " + name)
			},
			read: func(p string) ([]byte, error) {
				if filepath.Base(p) == "quiet.json" {
					return []byte(`{"dnd":true}`), nil
				}
				return nil, os.ErrNotExist
			},
			stat: func(p string) (os.FileInfo, error) {
				if filepath.Base(p) == "quiet.json" {
					return fakeFileInfo{name: "quiet.json"}, nil
				}
				return nil, os.ErrNotExist
			},
			wantState:  DNDStateOn,
			wantOn:     true,
			wantSource: "quickshell",
		},
		{
			name:   "gnome-shell server uses gsettings",
			server: "gnome-shell",
			look:   lookOnly("gsettings"),
			run: func(_ context.Context, name string, _ ...string) ([]byte, error) {
				if name == "gsettings" {
					return []byte("false\n"), nil // banners off == DND on
				}
				return nil, errors.New("unexpected: " + name)
			},
			read:      func(string) ([]byte, error) { return nil, os.ErrNotExist },
			stat:      func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
			wantState: DNDStateOn, wantOn: true, wantSource: "gnome",
		},
		{
			name:    "mako server uses makoctl",
			server:  "mako",
			desktop: "sway",
			look:    lookOnly("makoctl"),
			run: func(_ context.Context, name string, _ ...string) ([]byte, error) {
				if name == "makoctl" {
					return []byte("default\ndo-not-disturb\n"), nil
				}
				return nil, errors.New("unexpected: " + name)
			},
			read:      func(string) ([]byte, error) { return nil, os.ErrNotExist },
			stat:      func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
			wantState: DNDStateOn, wantOn: true, wantSource: "mako",
		},
		{
			name:      "unknown server with nothing applicable gives unknown plus warning",
			server:    "some-unknown-server",
			desktop:   "sway",
			look:      lookNo,
			run:       func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("nope") },
			read:      func(string) ([]byte, error) { return nil, os.ErrNotExist },
			stat:      func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
			wantState: DNDStateUnknown, wantOn: false, wantSource: "none",
		},
		{
			name:    "applicable detector that errors falls through only to other applicable detectors",
			server:  "mako",
			desktop: "sway",
			look:    lookOnly("makoctl", "gsettings"), // gsettings exists but must NOT be consulted (not GNOME)
			run: func(_ context.Context, name string, _ ...string) ([]byte, error) {
				switch name {
				case "makoctl":
					return nil, errors.New("makoctl crashed") // applicable but errored
				case "gsettings":
					return []byte("false\n"), nil // would be wrong to consult
				default:
					return nil, errors.New("unexpected: " + name)
				}
			},
			read:      func(string) ([]byte, error) { return nil, os.ErrNotExist },
			stat:      func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
			wantState: DNDStateUnknown, wantOn: false, wantSource: "none",
			wantSkip: []string{"mako", "gnome"}, // mako errored (skipped/recorded), gnome not applicable
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := DND{
				ServerName: tt.server,
				Desktop:    tt.desktop,
				LookPath:   tt.look,
				Run:        tt.run,
				ReadFile:   tt.read,
				Stat:       tt.stat,
				QuietPath:  tt.quietPath,
				Timeout:    time.Second,
			}
			st := d.Detect(context.Background())
			if st.State != tt.wantState {
				t.Fatalf("state=%s want %s (status=%+v)", st.State, tt.wantState, st)
			}
			if st.On != tt.wantOn {
				t.Fatalf("on=%v want %v (status=%+v)", st.On, tt.wantOn, st)
			}
			if st.Source != tt.wantSource {
				t.Fatalf("source=%q want %q (status=%+v)", st.Source, tt.wantSource, st)
			}
			if tt.wantState == DNDStateUnknown && st.Warning == "" {
				t.Fatalf("expected warning for unknown state: %+v", st)
			}
			skippedNames := map[string]bool{}
			for _, s := range st.Skipped {
				skippedNames[s.Name] = true
				if s.Reason == "" {
					t.Fatalf("skipped detector %q has empty reason", s.Name)
				}
			}
			for _, name := range tt.wantSkip {
				if !skippedNames[name] {
					t.Fatalf("expected %q in skipped, got %+v", name, st.Skipped)
				}
			}
			for _, name := range tt.wantNoSkip {
				if skippedNames[name] {
					t.Fatalf("did not expect %q in skipped, got %+v", name, st.Skipped)
				}
			}
		})
	}
}

type fakeFileInfo struct{ name string }

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() os.FileMode  { return 0o644 }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return false }
func (f fakeFileInfo) Sys() any           { return nil }

func TestDNDQuickshellReadsRealQuietJSONPath(t *testing.T) {
	// The prompt asks for a fake ~/.local/state/omarchy/notifications/quiet.json
	// containing {"dnd":true} to be read on a quickshell server.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	quiet := filepath.Join(home, ".local", "state", "omarchy", "notifications", "quiet.json")
	if err := os.MkdirAll(filepath.Dir(quiet), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(quiet, []byte(`{"dnd":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	d := DND{
		ServerName: "quickshell",
		Desktop:    "Hyprland",
		LookPath:   func(string) (string, error) { return "", errors.New("missing") },
		Run: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name == "gsettings" {
				return []byte("true\n"), nil // banners on; must NOT be consulted
			}
			return nil, errors.New("unexpected: " + name)
		},
		Timeout: time.Second,
	}
	st := d.Detect(context.Background())
	if st.State != DNDStateOn || !st.On || st.Source != "quickshell" {
		t.Fatalf("status = %+v", st)
	}
	// gnome must NOT have been consulted (if consulted it would return DND off).
	// It may be absent from skipped list because quickshell answered first.
}

func TestDNDFallsThroughOnlyToApplicableDetectors(t *testing.T) {
	lookNo := func(string) (string, error) { return "", errors.New("missing") }
	runNo := func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("unexpected") }
	_ = lookNo
	_ = runNo

	var consulted []string
	d := DND{
		ServerName: "quickshell",
		Desktop:    "Hyprland",
		Detectors: []Detector{
			{
				Name: "applicable-error",
				Check: func(context.Context) DetectorResult {
					consulted = append(consulted, "applicable-error")
					return DetectorResult{Applicable: true, Answered: false, Reason: "boom"}
				},
			},
			{
				Name: "not-applicable",
				Check: func(context.Context) DetectorResult {
					consulted = append(consulted, "not-applicable")
					return DetectorResult{Applicable: false, Reason: "nope"}
				},
			},
			{
				Name: "applicable-answer",
				Check: func(context.Context) DetectorResult {
					consulted = append(consulted, "applicable-answer")
					return DetectorResult{Applicable: true, Answered: true, On: true, Reason: "answered"}
				},
			},
		},
	}
	st := d.Detect(context.Background())
	if st.State != DNDStateOn || st.Source != "applicable-answer" {
		t.Fatalf("status=%+v", st)
	}
	// not-applicable was evaluated (to know it's not applicable) but must not be used as answer;
	// fallthrough went to next applicable detector.
	if len(consulted) != 3 || consulted[0] != "applicable-error" || consulted[1] != "not-applicable" || consulted[2] != "applicable-answer" {
		t.Fatalf("consulted=%v", consulted)
	}
	// the errored applicable detector is recorded in skipped
	if len(st.Skipped) != 2 {
		t.Fatalf("skipped=%+v", st.Skipped)
	}
	if st.Skipped[0].Name != "applicable-error" || st.Skipped[1].Name != "not-applicable" {
		t.Fatalf("skipped=%+v", st.Skipped)
	}
}
