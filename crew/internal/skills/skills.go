// Package skills is the crew's catalog of agent skills. A skill is a folder
// with a SKILL.md file (YAML frontmatter name/description plus a markdown
// playbook) and optional supporting files, the format used by omp and other
// coding agents. The catalog holds the embedded default skills plus any team
// skill directories from crew.yaml; each crew member gets the subset named in
// its profile, copied into its harness session.
package skills

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"windshift/crew/roles"
	"windshift/internal/agentskills"
)

// FileName is the playbook file every skill folder contains.
const FileName = "SKILL.md"

// maxSkillBytes caps a skill folder (playbook plus supporting files).
const maxSkillBytes = 4 << 20

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// Skill describes one catalog entry.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Source is "builtin" or the team directory the skill came from.
	Source string   `json:"source"`
	Files  []string `json:"files"`
	Hidden bool     `json:"hidden,omitempty"`

	fsys fs.FS
	root string
}

// Catalog is the set of available skills by name.
type Catalog struct {
	skills map[string]Skill
}

// Load builds the catalog from the embedded defaults and then dirs; a team
// skill replaces a built-in skill of the same name.
func Load(dirs []string) (*Catalog, error) {
	c := &Catalog{skills: map[string]Skill{}}
	if err := c.add(roles.SkillsFS(), "builtin"); err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); err != nil {
			return nil, fmt.Errorf("skills dir %s: %w", d, err)
		}
		if err := c.add(os.DirFS(d), d); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (c *Catalog) add(fsys fs.FS, source string) error {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return fmt.Errorf("skills %s: %w", source, err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := fs.ReadFile(fsys, path.Join(e.Name(), FileName))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("skills %s/%s: %w", source, e.Name(), err)
		}
		s, err := Parse(e.Name(), raw)
		if err != nil {
			return fmt.Errorf("skills %s/%s: %w", source, e.Name(), err)
		}
		s.Source, s.fsys, s.root = source, fsys, e.Name()
		if s.Files, err = listFiles(fsys, e.Name()); err != nil {
			return fmt.Errorf("skills %s/%s: %w", source, e.Name(), err)
		}
		c.skills[s.Name] = s
	}
	return nil
}

type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Hide        bool   `yaml:"hide"`
	NoModel     bool   `yaml:"disable-model-invocation"`
	Enabled     *bool  `yaml:"enabled"`
}

// Parse reads a SKILL.md file. The name defaults to the folder name; a
// description is required because it decides when the agent uses the skill.
func Parse(folder string, raw []byte) (Skill, error) {
	if len(raw) > agentskills.MaxBodyBytes {
		return Skill{}, fmt.Errorf("%s is larger than %d bytes", FileName, agentskills.MaxBodyBytes)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return Skill{}, fmt.Errorf("%s must start with YAML frontmatter (---)", FileName)
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return Skill{}, fmt.Errorf("%s frontmatter is not closed", FileName)
	}
	var fm frontmatter
	if err := yaml.Unmarshal([]byte(text[4:4+end]), &fm); err != nil {
		return Skill{}, fmt.Errorf("%s frontmatter: %w", FileName, err)
	}
	if fm.Name == "" {
		fm.Name = folder
	}
	if !nameRe.MatchString(fm.Name) {
		return Skill{}, fmt.Errorf("skill name %q must be lowercase letters, digits, '.', '_' or '-'", fm.Name)
	}
	if strings.TrimSpace(fm.Description) == "" {
		return Skill{}, fmt.Errorf("skill %s: description is required", fm.Name)
	}
	if err := agentskills.ValidateMetadata(fm.Name, fm.Description); err != nil {
		return Skill{}, fmt.Errorf("skill %s: %w", fm.Name, err)
	}
	if fm.Enabled != nil && !*fm.Enabled {
		return Skill{}, fmt.Errorf("skill %s is disabled (enabled: false)", fm.Name)
	}
	return Skill{Name: fm.Name, Description: strings.TrimSpace(fm.Description), Hidden: fm.Hide || fm.NoModel}, nil
}

func listFiles(fsys fs.FS, root string) ([]string, error) {
	var files []string
	var total int64
	err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: symlinks are not allowed in skills", p)
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if total += info.Size(); total > maxSkillBytes {
			return fmt.Errorf("skill folder is larger than %d bytes", maxSkillBytes)
		}
		files = append(files, strings.TrimPrefix(p, root+"/"))
		return nil
	})
	sort.Strings(files)
	return files, err
}

// List returns all skills sorted by name.
func (c *Catalog) List() []Skill {
	out := make([]Skill, 0, len(c.skills))
	for _, s := range c.skills {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns one skill.
func (c *Catalog) Get(name string) (Skill, bool) {
	s, ok := c.skills[name]
	return s, ok
}

// Check reports the names that are not in the catalog.
func (c *Catalog) Check(names []string) error {
	var missing []string
	for _, n := range names {
		if _, ok := c.skills[n]; !ok {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("unknown skills: %s", strings.Join(missing, ", "))
	}
	return nil
}

// Materialize replaces dst with one folder per named skill, ready to be used
// as a harness skills directory.
func (c *Catalog) Materialize(dst string, names []string) error {
	if err := c.Check(names); err != nil {
		return err
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o750); err != nil {
		return err
	}
	for _, n := range slices.Compact(slices.Sorted(slices.Values(names))) {
		s := c.skills[n]
		for _, f := range s.Files {
			raw, err := fs.ReadFile(s.fsys, path.Join(s.root, f))
			if err != nil {
				return err
			}
			if f == FileName {
				raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
			}
			target := filepath.Join(dst, n, filepath.FromSlash(f))
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				return err
			}
			if err := os.WriteFile(target, raw, 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}
