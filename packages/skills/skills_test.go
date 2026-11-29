package skills

import (
	"io/fs"
	"strings"
	"testing"
)

// Agents load a skill only when its frontmatter names it after its
// directory and says when to use it.
func TestSkillsHaveFrontmatter(t *testing.T) {
	dirs, err := fs.ReadDir(FS, ".")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no skills: %v", err)
	}
	for _, d := range dirs {
		b, err := fs.ReadFile(FS, d.Name()+"/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		front, _, ok := strings.Cut(strings.TrimPrefix(string(b), "---\n"), "\n---\n")
		if !strings.HasPrefix(string(b), "---\n") || !ok {
			t.Errorf("%s: no frontmatter", d.Name())
			continue
		}
		if !strings.Contains(front, "\nname: "+d.Name()+"\n") && !strings.HasPrefix(front, "name: "+d.Name()+"\n") {
			t.Errorf("%s: name does not match the directory", d.Name())
		}
		if !strings.Contains(front, "description: ") {
			t.Errorf("%s: no description", d.Name())
		}
	}
}
