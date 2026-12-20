package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wallyqs/boundaries.dev/manifest"
)

const (
	configPath  = ".boundaries/config"
	configLimit = 64 << 10
)

var configKeys = []string{"model", "api-base", "api-key", "trace-llm", "effort"}

// Keep the original lines so an edit in code preserves comments and other
// settings, including unexpanded credential references.
type projectConfig struct {
	lines     []string
	values    map[string]string
	locations map[string]int
}

func configKey(key string) string {
	key = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "_", "-")
	if key == "openai-api-key" {
		return "api-key"
	}
	if slices.Contains(configKeys, key) {
		return key
	}
	return ""
}

// A flat mapping of scalar values. There is no shell, YAML interpreter,
// command substitution, file inclusion or traversal of parent directories.
func configScalar(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	if strings.HasPrefix(v, `"`) {
		var err error
		v, err = strconv.Unquote(v)
		if err != nil {
			return "", fmt.Errorf("invalid quoted value")
		}
	} else if strings.HasPrefix(v, "'") {
		if len(v) < 2 || !strings.HasSuffix(v, "'") {
			return "", fmt.Errorf("unterminated quoted value")
		}
		v = v[1 : len(v)-1]
	}
	if !utf8.ValidString(v) || strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) ||
		strings.ContainsAny(v, "`") || strings.Contains(v, "$(") {
		return "", fmt.Errorf("expected one value or environment reference")
	}
	return v, nil
}

func parseProjectConfig(data []byte) (*projectConfig, error) {
	c := &projectConfig{values: make(map[string]string), locations: make(map[string]int)}
	if len(data) > configLimit {
		return nil, fmt.Errorf("%s exceeds 64 KiB", configPath)
	}
	if len(data) == 0 {
		return c, nil
	}
	c.lines = strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), "\n")
	for i, line := range c.lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, raw, ok := strings.Cut(line, ":")
		key := configKey(name)
		if !ok || key == "" {
			return nil, fmt.Errorf("%s:%d: expected one of %s followed by a colon", configPath, i+1, strings.Join(configKeys, ", "))
		}
		if _, exists := c.values[key]; exists {
			return nil, fmt.Errorf("%s:%d: duplicate %s", configPath, i+1, key)
		}
		value, err := configScalar(raw)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %s: %w", configPath, i+1, key, err)
		}
		c.values[key], c.locations[key] = value, i
	}
	return c, nil
}

func readProjectConfig(m *manifest.Manifest) (*projectConfig, error) {
	path := m.Path(configPath)
	for _, name := range []string{filepath.Dir(path), path} {
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return parseProjectConfig(nil)
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || name == path && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s requires a regular file and a real .boundaries directory", configPath)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, configLimit+1))
	if err != nil {
		return nil, err
	}
	return parseProjectConfig(data)
}

func (c *projectConfig) edit(changes map[string]string, unset string) (*projectConfig, error) {
	lines := slices.Clone(c.lines)
	for _, key := range configKeys {
		raw, ok := changes[key]
		if !ok {
			continue
		}
		line := key + ": " + raw
		if i, exists := c.locations[key]; exists {
			lines[i] = line
		} else {
			lines = append(lines, line)
		}
	}
	if i, exists := c.locations[unset]; exists {
		lines = slices.Delete(lines, i, i+1)
	}
	return parseProjectConfig([]byte(strings.Join(lines, "\n") + "\n"))
}

func (c *projectConfig) save(m *manifest.Manifest) error {
	path := m.Path(configPath)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// The file may hold a literal credential. Publish a private complete
	// replacement on the same filesystem, even when the old file was public.
	f, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	data := []byte(strings.Join(c.lines, "\n") + "\n")
	if len(bytes.TrimSpace(data)) == 0 {
		data = nil
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
