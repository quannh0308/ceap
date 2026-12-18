package app

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

var ErrUnknownApp = errors.New("app is not in the catalog")

type Entry struct {
	Manifest Manifest
	Raw      []byte
}

type Catalog struct {
	entries   []Entry
	templates map[string]string
	files     fs.FS
}

func LoadCatalog(files fs.FS) (Catalog, error) {
	matches, err := fs.Glob(files, "*/"+ManifestFile)
	if err != nil {
		return Catalog{}, fmt.Errorf("list apps: %w", err)
	}
	c := Catalog{templates: map[string]string{}, files: files}
	for _, file := range matches {
		e, err := readEntry(files, path.Dir(file))
		if err != nil {
			return Catalog{}, err
		}
		if err := c.addEntry(e, path.Dir(file)); err != nil {
			return Catalog{}, err
		}
	}
	return c, nil
}

func readEntry(files fs.FS, dir string) (Entry, error) {
	raw, err := fs.ReadFile(files, path.Join(dir, ManifestFile))
	if err != nil {
		return Entry{}, fmt.Errorf("read app %s: %w", dir, err)
	}
	m, problems := ParseManifest(raw)
	if len(problems) == 0 {
		sub, err := fs.Sub(files, dir)
		if err != nil {
			return Entry{}, fmt.Errorf("open app %s: %w", dir, err)
		}
		problems = ValidateManifest(&m, sub)
	}
	if len(problems) > 0 {
		return Entry{}, fmt.Errorf("app %s: %s: %s", dir, problems[0].Path, problems[0].Message)
	}
	if m.App != dir {
		return Entry{}, fmt.Errorf("app %s: app must equal the folder name", dir)
	}
	return Entry{Manifest: m, Raw: raw}, nil
}

func (c *Catalog) addEntry(e Entry, dir string) error {
	for _, t := range e.Manifest.Provides.Templates {
		if _, taken := c.templates[t.Name]; taken {
			return fmt.Errorf("app %s: template %s is provided twice", dir, t.Name)
		}
		c.templates[t.Name] = path.Join(dir, t.Dir)
	}
	c.entries = append(c.entries, e)
	return nil
}

func (c Catalog) Apps() []Entry {
	return slices.Clone(c.entries)
}

func (c Catalog) FindApp(id string) (Entry, error) {
	for i := range c.entries {
		if c.entries[i].Manifest.App == id {
			return c.entries[i], nil
		}
	}
	return Entry{}, fmt.Errorf("app %s: %w", id, ErrUnknownApp)
}

func (c Catalog) FindTemplateApp(template string) (string, bool) {
	for i := range c.entries {
		m := &c.entries[i].Manifest
		if slices.Contains(m.TemplateNames(), template) {
			return m.App, true
		}
	}
	return "", false
}

func (c Catalog) TemplateFS() fs.FS {
	return templateFS{templates: c.templates, files: c.files}
}

type templateFS struct {
	templates map[string]string
	files     fs.FS
}

func (t templateFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	first, rest, _ := strings.Cut(name, "/")
	dir, ok := t.templates[first]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	f, err := t.files.Open(path.Join(dir, rest))
	if err != nil {
		return nil, fmt.Errorf("open template file %s: %w", name, err)
	}
	return f, nil
}

func OpenTemplates(files fs.FS) fs.FS {
	c, err := LoadCatalog(files)
	if err != nil {
		return failedFS{err: err}
	}
	return c.TemplateFS()
}

type failedFS struct{ err error }

func (f failedFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: f.err}
}

// StageApps are the apps that may replace that stage for an outcome of that kind, in catalog order.
func (c Catalog) StageApps(stage, kind string) []Entry {
	var out []Entry
	for i := range c.entries {
		if _, ok := c.entries[i].Manifest.FindStage(stage, kind); ok {
			out = append(out, c.entries[i])
		}
	}
	return out
}
