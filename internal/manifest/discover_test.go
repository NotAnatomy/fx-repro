package manifest

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

var fixtures = filepath.Join("..", "..", "tests", "fixtures")

func names(s *Scan) []string {
	var out []string
	for _, r := range s.Resources {
		out = append(out, r.Name)
	}
	sort.Strings(out)
	return out
}

func find(t *testing.T, s *Scan, name string) Resource {
	t.Helper()
	for _, r := range s.Resources {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("resource %q not found; have %q", name, names(s))
	return Resource{}
}

func warningCodes(s *Scan) map[string][]string {
	out := map[string][]string{}
	for _, w := range s.Warnings {
		out[w.Code] = append(out[w.Code], w.Path)
	}
	return out
}

func TestDiscoverFixtures(t *testing.T) {
	s, err := Discover(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"fixture-base", "fixture-both-manifests", "fixture-broken", "fixture-cycle-a", "fixture-cycle-b",
		"fixture-legacy", "fixture-missing-dep", "fixture-needs-base", "fixture-nested-leaf",
		"fixture-nested-top", "fixture-odd-syntax", "fixture-provider",
	}
	if got := names(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("resources = %q\nwant        %q", got, want)
	}

	// Breadth-first: top-level resources come before anything in a category.
	if s.Resources[0].Name != "fixture-base" || s.Resources[2].Name != "fixture-needs-base" {
		t.Errorf("not breadth-first: first resources are %q", names(&Scan{Resources: s.Resources[:3]}))
	}

	leaf := find(t, s, "fixture-nested-leaf")
	if want := []string{"[nested]", "[deeper]"}; !reflect.DeepEqual(leaf.Categories, want) {
		t.Errorf("leaf categories = %q, want %q", leaf.Categories, want)
	}
	if leaf.RelPath != "[nested]/[deeper]/fixture-nested-leaf" {
		t.Errorf("leaf path = %q", leaf.RelPath)
	}
	if want := []string{"fixture-nested-top"}; !reflect.DeepEqual(leaf.Directives.Dependencies, want) {
		t.Errorf("leaf deps = %q, want %q", leaf.Directives.Dependencies, want)
	}

	if m := find(t, s, "fixture-legacy").Manifest; m != LegacyManifest {
		t.Errorf("legacy manifest = %q", m)
	}
	if deps := find(t, s, "fixture-legacy").Directives.Dependencies; !reflect.DeepEqual(deps, []string{"fixture-base"}) {
		t.Errorf("legacy deps = %q", deps)
	}

	both := find(t, s, "fixture-both-manifests")
	if both.Manifest != FXManifest || !reflect.DeepEqual(both.Directives.Dependencies, []string{"fixture-base"}) {
		t.Errorf("fxmanifest.lua must win over __resource.lua: %+v", both)
	}

	odd := find(t, s, "fixture-odd-syntax")
	wantOdd := []string{
		"fixture-base", "fixture-legacy", "fixture-needs-base", "fixture-virtual-db",
		"yarn", "chat", "/server:5848", "/onesync", "fixture-nested-top",
	}
	if !reflect.DeepEqual(odd.Directives.Dependencies, wantOdd) {
		t.Errorf("odd-syntax deps = %q\nwant              %q", odd.Directives.Dependencies, wantOdd)
	}
	if want := []string{"fixture-virtual-db"}; !reflect.DeepEqual(find(t, s, "fixture-provider").Directives.Provides, want) {
		t.Errorf("provider provides = %q", find(t, s, "fixture-provider").Directives.Provides)
	}
	if deps := find(t, s, "fixture-broken").Directives.Dependencies; !reflect.DeepEqual(deps, []string{"fixture-base"}) {
		t.Errorf("broken deps = %q, want the one before the error", deps)
	}

	codes := warningCodes(s)
	wantCodes := map[string][]string{
		CodeNoManifest:       {"[nested]/plain-folder"},
		CodeBothManifests:    {"[syntax]/fixture-both-manifests"},
		CodeParseError:       {"[syntax]/fixture-broken/fxmanifest.lua"},
		CodeIgnoredDirective: {"[syntax]/fixture-odd-syntax/fxmanifest.lua"},
	}
	if !reflect.DeepEqual(codes, wantCodes) {
		t.Errorf("warnings = %v\nwant       %v", codes, wantCodes)
	}
}

// TestFixturesAreSynthetic keeps tests/fixtures free of real resources.
func TestFixturesAreSynthetic(t *testing.T) {
	err := filepath.WalkDir(fixtures, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.HasPrefix(src, []byte("-- FIXTURE ONLY.")) {
			t.Errorf("%s does not start with the synthetic-fixture header", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverFXServerRules(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "dup", FXManifest), "dependency 'top'")
	write(t, filepath.Join(root, "[a]", "dup", FXManifest), "dependency 'nested'")
	write(t, filepath.Join(root, "[a]", "[b]", "[c]", "deep", LegacyManifest), "")
	write(t, filepath.Join(root, "[cat-with-manifest]", FXManifest), "")
	write(t, filepath.Join(root, "[cat-with-manifest]", "inner", FXManifest), "")
	write(t, filepath.Join(root, ".hidden", FXManifest), "")
	write(t, filepath.Join(root, "txAdmin", FXManifest), "")
	write(t, filepath.Join(root, ".git", "config"), "")
	write(t, filepath.Join(root, "chat", FXManifest), "")
	write(t, filepath.Join(root, "[a]", "yarn", FXManifest), "")
	write(t, filepath.Join(root, "empty", "README.txt"), "")
	write(t, filepath.Join(root, "loose-file.lua"), "")
	write(t, filepath.Join(root, "[", FXManifest), "") // "[" alone is not a category

	s, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := names(s), []string{"[", "deep", "dup", "inner"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resources = %q, want %q", got, want)
	}
	if got := find(t, s, "dup").Directives.Dependencies; !reflect.DeepEqual(got, []string{"top"}) {
		t.Errorf("duplicate: the top-level folder is found first and must win, got deps %q", got)
	}
	if got := find(t, s, "deep").Categories; !reflect.DeepEqual(got, []string{"[a]", "[b]", "[c]"}) {
		t.Errorf("deep categories = %q", got)
	}
	codes := warningCodes(s)
	want := map[string][]string{
		CodeSystemResource:    {"chat", "[a]/yarn"},
		CodeCategoryManifest:  {"[cat-with-manifest]"},
		CodeDuplicateResource: {"[a]/dup"},
		CodeNoManifest:        {"empty"},
	}
	if !reflect.DeepEqual(codes, want) {
		t.Errorf("warnings = %v\nwant       %v", codes, want)
	}
}

func TestDiscoverRootErrors(t *testing.T) {
	root := t.TempDir()
	if _, err := Discover(filepath.Join(root, "nope")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing root: err = %v", err)
	}
	file := filepath.Join(root, "file")
	write(t, file, "")
	if _, err := Discover(file); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("file root: err = %v", err)
	}
	s, err := Discover(root)
	if err != nil || len(s.Resources) != 0 {
		t.Errorf("empty root: %+v, %v", s, err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
}

func TestDiscoverStaysInsideRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "resources")
	outside := filepath.Join(base, "outside")
	write(t, filepath.Join(outside, "escaped", FXManifest), "dependency 'x'")
	write(t, filepath.Join(outside, "secret.lua"), "dependency 'leaked'")
	write(t, filepath.Join(root, "[real]", "target", FXManifest), "dependency 'inside'")
	write(t, filepath.Join(root, "manifest-link", "placeholder"), "")

	symlink(t, filepath.Join(outside, "escaped"), filepath.Join(root, "escaped"))
	symlink(t, outside, filepath.Join(root, "[outside-cat]"))
	symlink(t, filepath.Join(root, "[real]", "target"), filepath.Join(root, "alias"))
	symlink(t, root, filepath.Join(root, "[real]", "[loop]"))
	symlink(t, filepath.Join(outside, "secret.lua"), filepath.Join(root, "manifest-link", FXManifest))
	symlink(t, filepath.Join(base, "missing"), filepath.Join(root, "dangling"))

	s, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := names(s), []string{"alias", "manifest-link", "target"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resources = %q, want %q", got, want)
	}
	if deps := find(t, s, "alias").Directives.Dependencies; !reflect.DeepEqual(deps, []string{"inside"}) {
		t.Errorf("a link inside the root is followed; alias deps = %q", deps)
	}
	if deps := find(t, s, "manifest-link").Directives.Dependencies; len(deps) != 0 {
		t.Errorf("manifest outside the root was read: %q", deps)
	}
	codes := warningCodes(s)
	if got, want := codes[CodeOutsideRoot], []string{"[outside-cat]", "escaped", "manifest-link/fxmanifest.lua"}; !reflect.DeepEqual(got, want) {
		t.Errorf("outside_root warnings = %q, want %q", got, want)
	}
	if got := codes[CodeSymlinkLoop]; !reflect.DeepEqual(got, []string{"[real]/[loop]"}) {
		t.Errorf("symlink_loop warnings = %q", got)
	}
	if got := codes[CodeUnreadable]; !reflect.DeepEqual(got, []string{"dangling"}) {
		t.Errorf("unreadable warnings = %q", got)
	}
}
