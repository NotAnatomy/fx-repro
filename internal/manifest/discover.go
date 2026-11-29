package manifest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Manifest file names, in the order FXServer tries them
// (code/components/citizen-resources-metadata-lua/src/LuaMetaDataLoader.cpp).
// When fxmanifest.lua exists, __resource.lua is never opened.
const (
	FXManifest     = "fxmanifest.lua"
	LegacyManifest = "__resource.lua"
)

// maxManifestSize bounds how much of one manifest is read. Real manifests
// are a few KiB.
const maxManifestSize = 4 << 20

// Warning codes produced while walking the resources directory. Manifest
// Issue codes (parse_error, non_literal, ...) are reported as Warnings too.
const (
	CodeCategoryManifest  = "category_manifest"
	CodeDuplicateResource = "duplicate_resource"
	CodeNoManifest        = "no_manifest"
	CodeBothManifests     = "both_manifests"
	CodeSystemResource    = "system_resource_folder"
	CodeOutsideRoot       = "outside_root"
	CodeSymlinkLoop       = "symlink_loop"
	CodeUnreadable        = "unreadable"
	CodeTooLarge          = "manifest_too_large"
)

// Resource is one folder FXServer would load as a resource.
type Resource struct {
	// Name is the folder name. FXServer uses it as the resource name; a
	// `name '...'` line in the manifest is only metadata.
	Name string
	// Dir is the folder's path on this OS.
	Dir string
	// RelPath is Dir relative to the scan root, with "/" separators.
	RelPath string
	// Categories are the [bracketed] folders between the root and the
	// resource, outermost first.
	Categories []string
	// Manifest is FXManifest or LegacyManifest.
	Manifest   string
	Directives Directives
}

// Warning is a non-fatal problem. The scan always continues past it.
type Warning struct {
	Code     string
	Resource string // resource or category name, if any
	Path     string // relative to the scan root, "/" separators
	Line     int    // manifest line, or 0
	Message  string
}

// Scan is the result of Discover.
type Scan struct {
	Root      string
	Resources []Resource // breadth-first, name-sorted within each folder
	Warnings  []Warning
}

// Discover walks a resources directory the way FXServer's ScanResources does
// (code/components/citizen-server-impl/src/ServerResourceList.cpp):
//
//   - A folder whose name starts with "[" and ends with "]" is a category.
//     Its contents are scanned, breadth-first, to any depth.
//   - Any other folder is a resource named after the folder. FXServer does
//     not look inside it for more resources.
//   - ".git", hidden folders (leading "."), and "txadmin" (any case) are
//     skipped. "chat", "yarn", and "webpack" are skipped as well: FXServer
//     loads its own copies from system_resources (for chat, while the
//     resources_useSystemChat convar keeps its default of true).
//   - When two folders share a name, the first one found is used and the
//     rest are reported as duplicates.
//
// fx-repro also refuses to leave the root: a symlink or junction that
// resolves outside it is reported and not followed.
//
// Only a missing or unreadable root is an error. Everything else is a Warning.
func Discover(root string) (*Scan, error) {
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("resources directory %q does not exist", root)
		}
		return nil, fmt.Errorf("resources directory %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%q is not a directory", root)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resources directory %q: %w", root, err)
	}
	realRoot, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// Some Windows volumes (subst drives, some network shares) cannot be
		// resolved. The root itself is trusted; links under it still are.
		realRoot = abs
	}
	if _, err := os.ReadDir(root); err != nil {
		return nil, fmt.Errorf("cannot read resources directory %q: %w", root, err)
	}

	s := &scanner{
		root:     filepath.Clean(root),
		realRoot: realRoot,
		seen:     map[string]string{},
		visited:  map[string]bool{realRoot: true},
		result:   &Scan{Root: root},
	}
	s.walk()
	return s.result, nil
}

type folder struct {
	path       string // as reached from the root
	real       string // with symlinks resolved
	categories []string
}

type scanner struct {
	root     string
	realRoot string
	seen     map[string]string // resource name -> relative path of the one used
	visited  map[string]bool   // real paths of scanned folders
	result   *Scan
}

func (s *scanner) rel(path string) string {
	r, err := filepath.Rel(s.root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(r)
}

func (s *scanner) warn(code, resource, path string, line int, format string, args ...any) {
	s.result.Warnings = append(s.result.Warnings, Warning{
		Code: code, Resource: resource, Path: path, Line: line, Message: fmt.Sprintf(format, args...),
	})
}

func (s *scanner) walk() {
	queue := []folder{{path: s.root, real: s.realRoot}}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]

		entries, err := os.ReadDir(dir.path)
		if err != nil {
			s.warn(CodeUnreadable, "", s.rel(dir.path), 0, "cannot read folder: %v", err)
			continue
		}
		for _, e := range entries {
			name := e.Name()
			path := filepath.Join(dir.path, name)
			rel := s.rel(path)

			switch name {
			case ".git":
				continue
			case "chat", "yarn", "webpack":
				if isDir(e, path) {
					s.warn(CodeSystemResource, name, rel, 0, "skipped: FXServer uses its bundled system_resources copy of %q instead of this folder", name)
				}
				continue
			}

			real, ok := s.resolve(e, dir, path, rel)
			if !ok {
				continue
			}

			if isCategory(name) {
				if s.visited[real] {
					s.warn(CodeSymlinkLoop, name, rel, 0, "category already scanned through another path; not scanned again")
					continue
				}
				s.visited[real] = true
				if fileExists(filepath.Join(path, FXManifest)) || fileExists(filepath.Join(path, LegacyManifest)) {
					s.warn(CodeCategoryManifest, name, rel, 0, "%s is a category, but has a resource manifest (if this is meant to be a resource, don't use [] around the name)", name)
				}
				cats := append(append([]string(nil), dir.categories...), name)
				queue = append(queue, folder{path: path, real: real, categories: cats})
				continue
			}

			if first, dup := s.seen[name]; dup {
				s.warn(CodeDuplicateResource, name, rel, 0, "%s exists in more than one place (%s is used, the duplicate is %s)", name, first, rel)
				continue
			}
			if name[0] == '.' || strings.EqualFold(name, "txadmin") {
				continue
			}
			s.seen[name] = rel
			s.load(name, path, rel, dir.categories)
		}
	}
}

// isCategory matches FXServer's check: first byte '[' and last byte ']'.
func isCategory(name string) bool {
	return len(name) >= 2 && name[0] == '[' && name[len(name)-1] == ']'
}

// isDir reports whether an entry is, or links to, a folder.
func isDir(e fs.DirEntry, path string) bool {
	if e.IsDir() {
		return true
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// resolve returns the real path of a folder entry, or false if it is not a
// folder or must not be followed.
func (s *scanner) resolve(e fs.DirEntry, dir folder, path, rel string) (string, bool) {
	if e.IsDir() {
		// A plain folder inside an already-resolved folder needs no lookup.
		return filepath.Join(dir.real, e.Name()), true
	}
	if e.Type()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
		return "", false // a regular file
	}
	real, err := linkTarget(path, dir.real)
	if err != nil {
		if info, serr := os.Stat(path); serr == nil && !info.IsDir() {
			return "", false
		}
		s.warn(CodeUnreadable, e.Name(), rel, 0, "cannot resolve link: %v", err)
		return "", false
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return "", false
	}
	if !within(s.realRoot, real) {
		s.warn(CodeOutsideRoot, e.Name(), rel, 0, "link points outside the scanned directory; not followed")
		return "", false
	}
	return real, true
}

// linkTarget resolves a symlink or Windows junction to a real path.
// os.Readlink comes first because filepath.EvalSymlinks does not follow
// junctions (mount points) on Windows since Go 1.23; it would return the
// junction's own path, which looks like it is inside the root.
func linkTarget(path, parentReal string) (string, error) {
	target, err := os.Readlink(path)
	if err != nil {
		return filepath.EvalSymlinks(path)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(parentReal, target)
	}
	return filepath.EvalSymlinks(target)
}

// within reports whether path is root or inside it. Both must be absolute
// and symlink-free.
func within(root, path string) bool {
	r, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// load reads one resource folder's manifest and records the resource.
func (s *scanner) load(name, path, rel string, categories []string) {
	manifestName := ""
	switch {
	case fileExists(filepath.Join(path, FXManifest)):
		manifestName = FXManifest
		if fileExists(filepath.Join(path, LegacyManifest)) {
			s.warn(CodeBothManifests, name, rel, 0, "has both %s and %s; FXServer reads only %s", FXManifest, LegacyManifest, FXManifest)
		}
	case fileExists(filepath.Join(path, LegacyManifest)):
		manifestName = LegacyManifest
	default:
		s.warn(CodeNoManifest, name, rel, 0, "%s does not have a resource manifest (%s or %s); FXServer will not load it", name, FXManifest, LegacyManifest)
		return
	}

	res := Resource{
		Name:       name,
		Dir:        path,
		RelPath:    rel,
		Categories: append([]string{}, categories...),
		Manifest:   manifestName,
	}
	manifestPath := filepath.Join(path, manifestName)
	manifestRel := rel + "/" + manifestName

	src, err := s.readManifest(manifestPath)
	switch {
	case errors.Is(err, errOutsideRoot):
		s.warn(CodeOutsideRoot, name, manifestRel, 0, "manifest is a link to a file outside the scanned directory; not read")
	case errors.Is(err, errTooLarge):
		s.warn(CodeTooLarge, name, manifestRel, 0, "manifest is larger than %d bytes; not read", maxManifestSize)
	case err != nil:
		s.warn(CodeUnreadable, name, manifestRel, 0, "cannot read manifest: %v", err)
	default:
		res.Directives = Parse(src)
		for _, is := range res.Directives.Issues {
			s.warn(is.Code, name, manifestRel, is.Line, "%s", is.Message)
		}
	}
	s.result.Resources = append(s.result.Resources, res)
}

var (
	errOutsideRoot = errors.New("outside root")
	errTooLarge    = errors.New("too large")
)

func (s *scanner) readManifest(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		real, err := linkTarget(path, filepath.Dir(path))
		if err != nil {
			return nil, err
		}
		if !within(s.realRoot, real) {
			return nil, errOutsideRoot
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, err := io.ReadAll(io.LimitReader(f, maxManifestSize+1))
	if err != nil {
		return nil, err
	}
	if len(src) > maxManifestSize {
		return nil, errTooLarge
	}
	return src, nil
}
