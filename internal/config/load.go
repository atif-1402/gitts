package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Load reads the config at path on top of the defaults, so a partial (or
// missing) file is fine. Unknown keys are tolerated here on purpose: a typo
// must not stop the daemon from starting. `gitts config check` reports them.
//
// A file that does not exist is not an error; the defaults are returned.
func Load(path string) (*Config, error) {
	cfg := Defaults()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			cfg.Path = path
			return cfg, nil
		}
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if hasDeprecatedKey(data, "respect_dnd") {
		cfg.LoadWarnings = append(cfg.LoadWarnings, "sound.respect_dnd is no longer used; remove it (DND is handled by your notification server)")
	}
	cfg.Path = path
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func hasDeprecatedKey(data []byte, key string) bool {
	return bytes.Contains(data, []byte(key))
}

// Issue is one problem found by Check. Line and Column are 1-based; Line is 0
// for problems that have no position (semantic errors such as an out-of-range
// volume).
type Issue struct {
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Message string `json:"message"`
}

// Check parses path strictly and reports everything wrong with it: TOML syntax
// errors, unknown keys (with their position) and semantic problems. The caller
// gets fs.ErrNotExist when there is no file at path.
func Check(path string) ([]Issue, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	cfg := Defaults()
	dec := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields()
	decodeErr := dec.Decode(cfg)

	var issues []Issue
	switch decodeErr {
	case nil:
		issues = append(issues, semanticIssues(cfg)...)
	default:
		issues = append(issues, positionIssues(decodeErr)...)
		// A strict-decode complaint (unknown key) still leaves cfg fully
		// decoded, so semantic checks are worth running too. A syntax error
		// leaves the document half-read: fixing the syntax is the advice.
		var missing *toml.StrictMissingError
		if errors.As(decodeErr, &missing) {
			issues = append(issues, semanticIssues(cfg)...)
		}
	}
	issues = filterDeprecatedIssues(issues)
	return issues, nil
}

func filterDeprecatedIssues(issues []Issue) []Issue {
	out := make([]Issue, 0, len(issues))
	for _, is := range issues {
		if strings.Contains(is.Message, "respect_dnd") {
			continue
		}
		out = append(out, is)
	}
	return out
}

// semanticIssues maps config validation failures to issues without position.
func semanticIssues(cfg *Config) []Issue {
	problems := cfg.Problems()
	issues := make([]Issue, 0, len(problems))
	for _, p := range problems {
		issues = append(issues, Issue{Message: p})
	}
	return issues
}

// positionIssues turns a TOML decode error into issues that carry line and
// column numbers.
func positionIssues(err error) []Issue {
	var missing *toml.StrictMissingError
	if errors.As(err, &missing) {
		issues := make([]Issue, 0, len(missing.Errors))
		for _, e := range missing.Errors {
			issues = append(issues, decodeIssue(e))
		}
		return issues
	}
	var decodeErr *toml.DecodeError
	if errors.As(err, &decodeErr) {
		return []Issue{decodeIssue(*decodeErr)}
	}
	return []Issue{{Message: err.Error()}}
}

// decodeIssue builds one positioned issue. go-toml's plain Error() for an
// unknown key is just "toml: unknown field", so the key path from Key() is
// added when the message does not already mention it.
func decodeIssue(e toml.DecodeError) Issue {
	row, col := e.Position()
	msg := e.Error()
	if key := e.Key(); len(key) > 0 {
		last := key[len(key)-1]
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(last)) {
			msg = fmt.Sprintf("%s (%s)", msg, strings.Join(key, "."))
		}
	}
	return Issue{Line: row, Column: col, Message: msg}
}

// Init writes the fully commented default config at path. It refuses to
// overwrite an existing file unless force is set.
func Init(path string, force bool) error {
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s already exists (use --force to overwrite)", path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("stat %s: %w", path, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(DefaultTOML), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
