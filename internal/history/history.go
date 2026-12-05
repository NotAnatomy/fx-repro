// Package history reads and writes the plan state file: the search space,
// the current trial, and the verdicts recorded so far. It holds resource
// names and planner metadata only, never file contents or server secrets.
package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// SchemaVersion is the version of the state file. It changes only when an
// existing field changes meaning or is removed.
const SchemaVersion = 1

// State is the whole state file.
type State struct {
	SchemaVersion  int       `json:"schema_version"`
	Root           string    `json:"root"`
	Pinned         []string  `json:"pinned"`
	Candidates     []string  `json:"candidates"`
	Units          []Unit    `json:"units"`
	Trial          Trial     `json:"trial"`
	History        []Entry   `json:"history"`
	Baseline       []string  `json:"baseline"`
	Suspects       []string  `json:"suspects"`
	Done           bool      `json:"done"`
	StepsEstimated int       `json:"steps_estimated"`
	Warnings       []Warning `json:"warnings"`
}

// Unit is a group of resources that is always enabled or disabled as one:
// a single resource, or every member of a dependency cycle.
type Unit struct {
	Resources []string `json:"resources"`
}

// Trial is one proposed configuration.
type Trial struct {
	ID      int      `json:"id"`
	Enable  []string `json:"enable"`
	Disable []string `json:"disable"`
}

// Entry is the verdict recorded for one trial.
type Entry struct {
	ID      int    `json:"id"`
	Verdict string `json:"verdict"`
}

// Warning is a planner warning.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// CodeScanWarnings is the state warning that counts the scan's warnings.
const CodeScanWarnings = "scan_warnings"

// Read loads a state file. A missing file returns an error that matches
// fs.ErrNotExist. Verdict values are not checked here; the planner does that.
func Read(path string) (*State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("state file %q: %w", path, err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("state file %q is not valid: %v", path, err)
	}
	if st.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("state file %q has schema_version %d; this fx-repro reads %d", path, st.SchemaVersion, SchemaVersion)
	}
	for i, e := range st.History {
		if e.ID != i+1 {
			return nil, fmt.Errorf("state file %q: history entry %d has id %d, want %d", path, i+1, e.ID, i+1)
		}
	}
	st.normalize()
	return &st, nil
}

// Write saves a state file with WriteFile. Nil lists in st are replaced with
// empty ones first.
func Write(path string, st *State) error {
	st.normalize()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := WriteFile(path, append(data, '\n')); err != nil {
		return fmt.Errorf("cannot write state file %q: %w", path, err)
	}
	return nil
}

// WriteFile writes data to path, creating its folder as needed. It writes to
// a temporary file in the same folder and renames it into place, so a link
// at path is replaced, not written through. On Windows an existing file is
// removed first, because rename cannot replace it. It refuses a path named
// server.cfg.
func WriteFile(path string, data []byte) error {
	if IsServerCfg(path) {
		return errors.New("fx-repro never writes a file named server.cfg")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".fx-repro-*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = replaceFile(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// IsServerCfg reports whether the last element of path, with either
// separator, is server.cfg in any case. Trailing dots and spaces are
// ignored, as Windows ignores them.
func IsServerCfg(path string) bool {
	base := path[strings.LastIndexAny(path, `/\`)+1:]
	return strings.EqualFold(strings.TrimRight(base, ". "), "server.cfg")
}

// replaceFile moves tmp onto dest. Windows cannot rename over an existing
// file, so in that case dest is removed first.
func replaceFile(tmp, dest string) error {
	if err := os.Rename(tmp, dest); err == nil {
		return nil
	} else if remErr := os.Remove(dest); remErr != nil && !errors.Is(remErr, fs.ErrNotExist) {
		return err
	}
	return os.Rename(tmp, dest)
}

func (st *State) normalize() {
	for _, list := range []*[]string{&st.Pinned, &st.Candidates, &st.Baseline, &st.Suspects, &st.Trial.Enable, &st.Trial.Disable} {
		if *list == nil {
			*list = []string{}
		}
	}
	for i := range st.Units {
		if st.Units[i].Resources == nil {
			st.Units[i].Resources = []string{}
		}
	}
	if st.Units == nil {
		st.Units = []Unit{}
	}
	if st.History == nil {
		st.History = []Entry{}
	}
	if st.Warnings == nil {
		st.Warnings = []Warning{}
	}
}
