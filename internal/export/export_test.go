package export

import (
	"strings"
	"testing"

	"github.com/Anatomydotexe/fx-repro/internal/history"
)

func TestScrub(t *testing.T) {
	root := `C:\Users\Jo Smith\fx\resources`
	home := `C:\Users\Jo Smith`
	for in, want := range map[string]string{
		`cannot read folder: open C:\Users\Jo Smith\fx\resources\[x]\y: Access is denied.`: `cannot read folder: open <resources-dir>\[x]\y: Access is denied.`,
		`open C:/Users/Jo Smith/other: denied`:                                             `open <home>/other: denied`,
		`cannot resolve link: lstat /home/alice/fx/a: permission denied`:                   `cannot resolve link: lstat <path> permission denied`,
		`see "/tmp/x/y" and \\server\share\z`:                                              `see "<path>" and <path>`,
		`[core]/db/fxmanifest.lua needs /onesync and /server:5848`:                         `[core]/db/fxmanifest.lua needs /onesync and /server:5848`,
	} {
		if got := scrub(in, root, home); got != want {
			t.Errorf("scrub(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestCfgQuoting(t *testing.T) {
	st := &history.State{Trial: history.Trial{ID: 1, Enable: []string{"plain-name_1.x", "my hud", "a#b"}, Disable: []string{"bad\"q", "x\nsv_hostname y"}}}
	cfg := Cfg(Build(st, nil, nil, "", ""))
	want := "ensure plain-name_1.x\nensure \"my hud\"\nensure \"a#b\"\n" +
		"# cannot write stop \"bad\\\"q\": the name has a quote or control character\n" +
		"# cannot write stop \"x\\nsv_hostname y\": the name has a quote or control character\n"
	if !strings.HasSuffix(cfg, "\n\n"+want) {
		t.Errorf("cfg:\n%s\nwant suffix:\n%s", cfg, want)
	}
	for _, line := range strings.Split(strings.TrimSuffix(cfg, "\n"), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "ensure ") && !strings.HasPrefix(line, "stop ") {
			t.Errorf("cfg line %q is not a comment, ensure, or stop", line)
		}
	}
}
