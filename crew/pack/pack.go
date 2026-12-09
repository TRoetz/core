// Package pack holds Crew knowledge packs: trees of Markdown pages (templates
// and engineering standards) that `crew pack apply` writes into a Windshift
// workspace as knowledge pages. Agents read them with search_knowledge and
// get_page, and the Architect fills the templates in for each feature.
//
// A pack is a directory: every .md file is a page titled by its first "# "
// heading, every sub-directory is a section whose own page is _index.md, and
// files and directories are ordered by name (use NN- prefixes). The embedded
// default pack is an organisation-agnostic example meant to be replaced or
// extended with a team's own standards.
package pack

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

//go:embed all:default
var defaultFS embed.FS

// IndexFile is the page content of a section (directory).
const IndexFile = "_index.md"

// Page is one knowledge page and its children.
type Page struct {
	Path     string  `json:"path"`
	Title    string  `json:"title"`
	Content  string  `json:"-"`
	Children []*Page `json:"children,omitempty"`
}

// Default returns the embedded example pack.
func Default() (*Page, error) {
	sub, err := fs.Sub(defaultFS, "default")
	if err != nil {
		return nil, err
	}
	return Load(sub)
}

// Load reads a pack from fsys. Its root _index.md becomes the root page.
func Load(fsys fs.FS) (*Page, error) {
	return loadDir(fsys, ".")
}

func loadDir(fsys fs.FS, dir string) (*Page, error) {
	index := path.Join(dir, IndexFile)
	page, err := loadFile(fsys, index)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: section needs an %s", dir, IndexFile)
	}
	if err != nil {
		return nil, err
	}
	page.Path = dir
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	titles := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == IndexFile {
			continue
		}
		var child *Page
		switch {
		case e.IsDir():
			child, err = loadDir(fsys, path.Join(dir, name))
		case strings.HasSuffix(name, ".md"):
			child, err = loadFile(fsys, path.Join(dir, name))
		default:
			continue
		}
		if err != nil {
			return nil, err
		}
		if prev, dup := titles[child.Title]; dup {
			return nil, fmt.Errorf("%s and %s share the title %q; titles must be unique within a section", prev, child.Path, child.Title)
		}
		titles[child.Title] = child.Path
		page.Children = append(page.Children, child)
	}
	return page, nil
}

func loadFile(fsys fs.FS, name string) (*Page, error) {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	first, _, _ := strings.Cut(strings.TrimLeft(content, "\n"), "\n")
	title, ok := strings.CutPrefix(first, "# ")
	title = strings.TrimSpace(title)
	if !ok || title == "" {
		return nil, fmt.Errorf("%s: first line must be a '# Title' heading", name)
	}
	return &Page{Path: name, Title: title, Content: content}, nil
}

// Walk visits p and its descendants depth-first, parents before children.
func (p *Page) Walk(fn func(page *Page, depth int) error) error {
	return p.walk(fn, 0)
}

func (p *Page) walk(fn func(*Page, int) error, depth int) error {
	if err := fn(p, depth); err != nil {
		return err
	}
	for _, c := range p.Children {
		if err := c.walk(fn, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// Count returns the number of pages in the tree.
func (p *Page) Count() int {
	n := 0
	_ = p.Walk(func(*Page, int) error { n++; return nil })
	return n
}
