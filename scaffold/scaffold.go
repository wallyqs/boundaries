// Package scaffold lays out a boundaries project the way NQ, Sumi and Zizek
// are laid out: a read-only oracle under repos/, an extractor under
// compiler/oracle/, the IR and its specs under ir/, measured fixtures under
// ir/conformance/, generated packages under packages/, the docs that carry a
// project between sessions, and the skills that tell an agent how to work it.
package scaffold

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
	"time"

	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

//go:embed templates
var templates embed.FS

// Data is what the templates see.
type Data struct {
	Name        string
	Ident       string
	Module      string // the Go module path, when Go is a target
	Targets     []string
	OracleName  string
	OracleRepo  string
	OraclePath  string
	OracleRef   string
	IRRoot      string
	Conformance string
	Spec        string
	Contract    string
	Date        string
	Title       string
	OpReference string
	HasGo       bool
}

func data(m *manifest.Manifest) Data {
	d := Data{
		Name:        m.Name,
		Ident:       strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(m.Name, "-", "_"), ".", "_")),
		Targets:     m.TargetNames(),
		OracleName:  m.Oracle.Name,
		OracleRepo:  m.Oracle.Repo,
		OraclePath:  m.Oracle.Path,
		OracleRef:   m.Oracle.Ref,
		IRRoot:      m.IR.Root,
		Conformance: m.IR.Conformance,
		Spec:        m.IR.Spec,
		Date:        time.Now().Format("2006-01-02"),
		OpReference: ir.OpReference(),
	}
	if t, ok := m.Targets["go"]; ok {
		d.Module = t.Module
		d.HasGo = true
	}
	if m.Oracle.Inventory != nil {
		d.Contract = m.Oracle.Inventory.Contract
	}
	for _, t := range m.Targets {
		if t.Ident != "" {
			d.Ident = t.Ident
			break
		}
	}
	return d
}

// render executes an embedded template with [[ ]] delimiters, so Taskfile
// and Markdown braces survive untouched.
func render(name string, d Data) (string, error) {
	src, err := templates.ReadFile("templates/" + name)
	if err != nil {
		return "", err
	}
	t, err := template.New(name).Delims("[[", "]]").Parse(string(src))
	if err != nil {
		return "", fmt.Errorf("template %s: %v", name, err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, d); err != nil {
		return "", fmt.Errorf("template %s: %v", name, err)
	}
	return buf.String(), nil
}

// destination maps a template path to its place in the project.
func destination(d Data, tmpl string) string {
	switch tmpl {
	case "gitignore.tmpl":
		return ".gitignore"
	case "ir/root.bir.tmpl":
		return d.IRRoot
	case "history-entry.md.tmpl":
		return "" // only through Handoff
	}
	if strings.HasPrefix(tmpl, "skills/") {
		return ".claude/" + strings.TrimSuffix(tmpl, ".tmpl")
	}
	if strings.HasPrefix(tmpl, "ir/spec/") {
		return filepath.Join(d.Spec, strings.TrimSuffix(strings.TrimPrefix(tmpl, "ir/spec/"), ".tmpl"))
	}
	return strings.TrimSuffix(tmpl, ".tmpl")
}

// Project creates a new project directory from a manifest. Existing files
// are never overwritten, so init is safe to rerun in a partially built tree.
func Project(m *manifest.Manifest) ([]string, error) {
	root := m.Root()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	// The project owns its oracle inventory when the oracle is Go; a project
	// with another oracle language fills in a command later.
	if m.Oracle.Inventory == nil {
		m.Oracle.Inventory = &manifest.Inventory{Kind: "go", Package: m.Oracle.Path, Contract: "ir/contract.json"}
	}
	var created []string
	manifestPath := filepath.Join(root, manifest.FileName)
	if _, err := os.Stat(manifestPath); err != nil {
		if err := m.Save(); err != nil {
			return nil, err
		}
		created = append(created, manifest.FileName)
	}
	d := data(m)
	var names []string
	fs.WalkDir(templates, "templates", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, strings.TrimPrefix(path, "templates/"))
		}
		return nil
	})
	sort.Strings(names)
	for _, name := range names {
		dest := destination(d, name)
		if dest == "" {
			continue
		}
		path := filepath.Join(root, dest)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		content, err := render(name, d)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return nil, err
		}
		created = append(created, dest)
	}
	for _, dir := range []string{m.IR.Conformance, filepath.Dir(m.Oracle.Path), "docs/history", "packages"} {
		path := filepath.Join(root, dir)
		if err := os.MkdirAll(path, 0o755); err != nil {
			return nil, err
		}
		keep := filepath.Join(path, ".gitkeep")
		if entries, _ := os.ReadDir(path); len(entries) == 0 {
			os.WriteFile(keep, nil, 0o644)
			created = append(created, filepath.Join(dir, ".gitkeep"))
		}
	}
	return created, nil
}

// Skills installs (or refreshes) the agent skills in .claude/skills.
func Skills(m *manifest.Manifest) ([]string, error) {
	d := data(m)
	var written []string
	var names []string
	fs.WalkDir(templates, "templates/skills", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, strings.TrimPrefix(path, "templates/"))
		}
		return nil
	})
	sort.Strings(names)
	for _, name := range names {
		dest := destination(d, name)
		content, err := render(name, d)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(m.Root(), dest)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return nil, err
		}
		written = append(written, dest)
	}
	return written, nil
}

// Handoff creates a dated history entry and links it from docs/HISTORY.md.
func Handoff(m *manifest.Manifest, date, title string) (string, error) {
	d := data(m)
	d.Date, d.Title = date, title
	slug := date
	if title != "" {
		slug += "-" + strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(title, "/", " ")), "-"))
	}
	rel := filepath.Join("docs", "history", slug+".md")
	path := filepath.Join(m.Root(), rel)
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("%s already exists", rel)
	}
	content, err := render("history-entry.md.tmpl", d)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	history := filepath.Join(m.Root(), "docs", "HISTORY.md")
	line := fmt.Sprintf("- [%s](history/%s.md)", strings.TrimSpace(date+" "+title), slug)
	existing, err := os.ReadFile(history)
	if err != nil {
		existing = []byte("# History\n\nOne entry per checkpoint, newest first. HANDOFF.md is the current state; this is the record behind it.\n\n")
	}
	text := string(existing)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	marker := "newest first."
	if idx := strings.Index(text, marker); idx >= 0 {
		// Insert after the paragraph that follows the heading.
		rest := text[idx:]
		nl := strings.Index(rest, "\n\n")
		if nl >= 0 {
			pos := idx + nl + 2
			text = text[:pos] + line + "\n" + text[pos:]
		} else {
			text += line + "\n"
		}
	} else {
		text += line + "\n"
	}
	if err := os.WriteFile(history, []byte(text), 0o644); err != nil {
		return "", err
	}
	return rel, nil
}
