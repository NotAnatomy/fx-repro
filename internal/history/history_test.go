package history

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", ".fx-repro", "state.json")
	st := &State{
		SchemaVersion: SchemaVersion,
		Root:          "/srv/resources",
		Candidates:    []string{"a", "b"},
		Units:         []Unit{{Resources: []string{"a"}}, {Resources: []string{"b"}}},
		Trial:         Trial{ID: 2, Enable: []string{"a"}},
		History:       []Entry{{ID: 1, Verdict: "crash"}},
	}
	if err := Write(path, st); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "null") {
		t.Errorf("state has a null:\n%s", data)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, st) {
		t.Errorf("read %+v\nwrote %+v", got, st)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestReadErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := Read(filepath.Join(dir, "none.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: err = %v", err)
	}
	for name, content := range map[string]string{
		"not valid":        `{"schema_version": 1,`,
		"schema_version 2": `{"schema_version": 2}`,
		"schema_version 0": `{}`,
		"has id 3, want 2": `{"schema_version": 1, "history": [{"id": 1, "verdict": "crash"}, {"id": 3, "verdict": "works"}]}`,
	} {
		path := filepath.Join(dir, "state.json")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(path); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: err = %v", content, err)
		}
	}
}

func TestWriteError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Write(filepath.Join(file, "state.json"), &State{}); err == nil {
		t.Error("writing under a file succeeded")
	}
}

func TestWriteOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	first := &State{SchemaVersion: SchemaVersion, Root: "/a", Candidates: []string{"x"}, Trial: Trial{ID: 1, Enable: []string{"x"}}}
	second := &State{SchemaVersion: SchemaVersion, Root: "/a", Candidates: []string{"x", "y"}, Trial: Trial{ID: 2, Enable: []string{"x"}, Disable: []string{"y"}}, History: []Entry{{ID: 1, Verdict: "works"}}}
	if err := Write(path, first); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, second); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, second) {
		t.Errorf("read %+v\nwrote %+v", got, second)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}
