package manifest

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseDependencies(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		deps  []string
		codes []string // issue codes, in order
	}{
		{"single quotes", `dependency 'a'`, []string{"a"}, nil},
		{"double quotes", `dependency "a"`, []string{"a"}, nil},
		{"long bracket", `dependency [[a]]`, []string{"a"}, nil},
		{"leveled long bracket", `dependency [==[a]==]`, []string{"a"}, nil},
		{"parentheses", `dependency('a')`, []string{"a"}, nil},
		{"parentheses with spaces", `dependency ( "a" )`, []string{"a"}, nil},
		{"plural table", `dependencies { 'a', "b"; [[c]], }`, []string{"a", "b", "c"}, nil},
		{"plural table in parentheses", `dependencies({ 'a', 'b' })`, []string{"a", "b"}, nil},
		{"singular with table", `dependency { 'a', 'b' }`, []string{"a", "b"}, nil},
		{"empty table", `dependencies {}`, nil, nil},
		{"multiline table", "dependencies {\n  'a',\n\n  'b'\n}", []string{"a", "b"}, nil},
		{"several statements on one line", `dependency 'a' dependency "b"; dependency('c')`, []string{"a", "b", "c"}, nil},
		{"mixed quoting in one table", `dependencies { 'a', "b", [=[c]=] }`, []string{"a", "b", "c"}, nil},
		{"keyed fields are skipped", `dependencies { 'a', key = 'x', ['k'] = 'y', 'b' }`, []string{"a", "b"}, nil},
		{"chained extra argument is not a dependency", `dependency 'a' { 'x' } dependency 'b' 'y'`, []string{"a", "b"}, nil},
		{"duplicates kept in order", `dependency 'a' dependency 'a'`, []string{"a", "a"}, nil},
		{"constraints are kept raw", `dependencies { '/server:5848', '/onesync', 'a' }`, []string{"/server:5848", "/onesync", "a"}, nil},
		{"escapes are decoded", `dependency 'a\x2db' dependency "c\"d"`, []string{"a-b", `c"d`}, nil},
		{"dependencie key is read", `dependencie 'a'`, []string{"a"}, nil},

		{"line comment", "-- dependency 'x'\ndependency 'a'", []string{"a"}, nil},
		{"trailing comment", "dependency 'a' -- dependency 'x'", []string{"a"}, nil},
		{"block comment", "--[[ dependency 'x'\ndependency 'y' ]] dependency 'a'", []string{"a"}, nil},
		{"leveled block comment", "--[==[ ]] dependency 'x' ]==] dependency 'a'", []string{"a"}, nil},
		{"--[ is a line comment", "--[ dependency 'x'\ndependency 'a'", []string{"a"}, nil},
		{"comment marker inside a string", `description 'a -- b' dependency 'a'`, []string{"a"}, nil},
		{"directive inside a string", `description "dependency 'x'" dependency 'a'`, []string{"a"}, nil},
		{"comment inside a table", "dependencies {\n 'a', -- 'x',\n --[[ 'y', ]] 'b' }", []string{"a", "b"}, nil},

		{"case matters", `Dependency 'x'`, nil, nil},
		{"field access is not a directive", `x.dependency 'a' y:dependency 'b'`, nil, nil},
		{"assignment is not a call", `local dependency = 'a' dependencies = { 'b' }`, nil, nil},
		{"function definition is not a call", `function dependency(x) end`, nil, nil},

		{"plural with a string is ignored by FXServer", `dependencies 'a'`, nil, []string{CodeIgnoredDirective}},
		{"inside a function body", `local function f() dependency 'a' end`, nil, []string{CodeInFunction}},
		{"inside if", `if x then dependency 'a' end`, []string{"a"}, []string{CodeConditional}},
		{"non-literal argument", `dependency(name)`, nil, []string{CodeNonLiteral}},
		{"non-literal table entries", `dependencies { 'a', name, 'b' .. 'c', 'd' }`, []string{"a", "d"}, []string{CodeNonLiteral, CodeNonLiteral}},
		{"no argument", `dependency()`, nil, []string{CodeNonLiteral}},

		{"unterminated string keeps earlier directives", "dependency 'a'\ndescription 'oops\ndependency 'b'", []string{"a"}, []string{CodeParseError}},
		{"unterminated block comment", "dependency 'a' --[[ dependency 'b'", []string{"a"}, []string{CodeParseError}},
		{"unterminated long string", "dependency [[a", nil, []string{CodeParseError}},
		{"unclosed table", "dependencies { 'a'", []string{"a"}, []string{CodeParseError}},
		{"stray closer", "dependency 'a' }", []string{"a"}, []string{CodeParseError}},
		{"unclosed block", "if x then dependency 'a'", []string{"a"}, []string{CodeConditional, CodeParseError}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Parse([]byte(tt.src))
			if !reflect.DeepEqual(got.Dependencies, tt.deps) {
				t.Errorf("dependencies = %q, want %q", got.Dependencies, tt.deps)
			}
			var codes []string
			for _, is := range got.Issues {
				codes = append(codes, is.Code)
			}
			if !reflect.DeepEqual(codes, tt.codes) {
				t.Errorf("issue codes = %q, want %q (issues: %+v)", codes, tt.codes, got.Issues)
			}
		})
	}
}

func TestParseProvides(t *testing.T) {
	got := Parse([]byte("provide 'a'\nprovides { 'b', 'c' }\nprovide('d')"))
	if want := []string{"a", "b", "c", "d"}; !reflect.DeepEqual(got.Provides, want) {
		t.Fatalf("provides = %q, want %q", got.Provides, want)
	}
	if len(got.Dependencies) != 0 || len(got.Issues) != 0 {
		t.Fatalf("unexpected output: %+v", got)
	}
}

func TestParseLineEndingsAndBOM(t *testing.T) {
	src := "\xef\xbb\xbf-- header\r\nfx_version 'cerulean'\r\n\r\ndependencies {\r\n  'a',\r\n  'b'\r\n}\r\ndependency 'c' x = 'unterminated\r\n"
	got := Parse([]byte(src))
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got.Dependencies, want) {
		t.Fatalf("dependencies = %q, want %q", got.Dependencies, want)
	}
	if len(got.Issues) != 1 || got.Issues[0].Line != 8 {
		t.Fatalf("want one issue on line 8, got %+v", got.Issues)
	}
}

func TestParseIssueLines(t *testing.T) {
	got := Parse([]byte("fx_version 'cerulean'\n--[[\nmulti\nline\n]]\ndependencies 'a'\n"))
	if len(got.Issues) != 1 || got.Issues[0].Line != 6 {
		t.Fatalf("want one issue on line 6, got %+v", got.Issues)
	}
	if !strings.Contains(got.Issues[0].Message, "dependency '...'") {
		t.Errorf("message lacks a fix hint: %q", got.Issues[0].Message)
	}
}

func TestParseNeverPanics(t *testing.T) {
	inputs := []string{
		"", "dependency", "dependency(", "dependency({", "dependencies {", "dependencies { 'a' ,",
		"[", "[=", "[==[", "--", "--[", "--[=", "'", "\"\\", "'\\x", "'\\u{", "`", "end end until",
		"function", "function a.b:c(", "dependency 'a' (", "dependency 'a' {", ")))", "}}}",
		"dependency ({ 'a' } .. 'b')", "dependencies { [ 'k' ] = 'v', [[s]] }",
	}
	for _, in := range inputs {
		Parse([]byte(in))
	}
}
