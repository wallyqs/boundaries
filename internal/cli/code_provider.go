package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/learn"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const fireworksBase = "https://api.fireworks.ai/inference/v1"

var errConfigUnset = errors.New("variable is empty. Set it in the environment or project .env")

// Do not source a shell file or search the oracle or parent directories.
func projectEnv(m *manifest.Manifest) map[string]string {
	path := m.Path(".env")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > configLimit {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	env := make(map[string]string)
	scan := bufio.NewScanner(io.LimitReader(f, configLimit))
	for scan.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(scan.Text()), "export "))
		name, raw, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") || strings.Contains(raw, "$") {
			continue
		}
		if v, err := configScalar(raw); err == nil {
			env[strings.TrimSpace(name)] = v
		}
	}
	if scan.Err() != nil {
		return nil
	}
	return env
}

// Only a complete provider configuration can select Fireworks. Never
// combine an inherited key with a project-supplied endpoint, evaluate shell
// expressions, or search the oracle checkout or parent directories.
func (s *goalSettings) codeProvider(m *manifest.Manifest) {
	if s.options.NoModel || s.options.LM != nil || s.modelSet && s.options.Model != "openai/firerouter" {
		return
	}
	key, endpoint := os.Getenv("FIREWORKS_API_KEY"), os.Getenv("FIREWORKS_API_URL")
	if key == "" && endpoint == "" {
		env := projectEnv(m)
		key, endpoint = env["FIREWORKS_API_KEY"], env["FIREWORKS_API_URL"]
		if strings.TrimSuffix(endpoint, "/") != fireworksBase {
			key, endpoint = "", ""
		}
	}
	if key != "" && endpoint != "" && (s.options.APIBase == "" || s.options.APIBase == endpoint) {
		if s.options.HasProviderKey() {
			s.options.Model, s.options.APIBase = "openai/firerouter", endpoint
		} else {
			s.options.ConfigureFireworks(endpoint, key)
		}
	}
	// Don't advertise an active model when a new project has no credentials.
	if !s.modelSet && !s.options.HasProviderKey() && s.options.APIBase == "" && m.Synthesis != nil && m.Synthesis.Discover &&
		s.options.Model == learn.DefaultModel && os.Getenv("ANTHROPIC_API_KEY") == "" {
		s.options.Model, s.options.NoModel = "", true
	}
}

// These values are the command line before reading a project file. Reuse
// them on /config edits so removing a key restores the original default.
type configDefaults struct {
	base  goalSettings
	flags map[string]bool
}

func launchDefaults(fs *flag.FlagSet, s *goalSettings) configDefaults {
	d := configDefaults{base: *s, flags: make(map[string]bool)}
	fs.Visit(func(f *flag.Flag) { d.flags[f.Name] = true })
	// A task wrapper can supply defaults without pretending that the user
	// supplied explicit flags. Project settings can then override them.
	if level := os.Getenv("BOUNDARIES_EFFORT"); !d.flags["effort"] && level != "" {
		d.base.options.Effort = level
	}
	if trace := os.Getenv("BOUNDARIES_TRACE_LLM"); !d.flags["trace-llm"] && trace != "" {
		d.base.traceMode = trace
	}
	return d
}

// Environment references occupy the whole scalar. Only provider credentials
// may use a secret variable. Public settings can appear in traces and views.
var configVariables = map[string][]string{
	"api-key":   {"FIREWORKS_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "BOUNDARIES_API_KEY"},
	"api-base":  {"FIREWORKS_API_URL", "OPENAI_API_BASE", "OPENAI_BASE_URL", "BOUNDARIES_API_BASE"},
	"model":     {"BOUNDARIES_MODEL", "FIREWORKS_MODEL"},
	"trace-llm": {"BOUNDARIES_TRACE", "BOUNDARIES_TRACE_LLM"},
	"effort":    {"BOUNDARIES_EFFORT"},
}

func configValue(key, raw string, env map[string]string) (string, error) {
	for depth := 0; strings.HasPrefix(raw, "$"); depth++ {
		if depth > 4 {
			return "", fmt.Errorf("too many nested defaults")
		}
		name, fallback := raw[1:], ""
		if strings.HasPrefix(name, "{") && strings.HasSuffix(name, "}") {
			name, fallback, _ = strings.Cut(name[1:len(name)-1], ":-")
		}
		if !slices.Contains(configVariables[key], name) {
			return "", fmt.Errorf("expected a literal or a reference to %s", strings.Join(configVariables[key], ", "))
		}
		if v := os.Getenv(name); v != "" {
			return v, nil
		}
		if v := env[name]; v != "" {
			return v, nil
		}
		raw = fallback
	}
	return raw, nil
}

func configEndpoint(base string) error {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("expected an HTTP(S) URL without credentials, query or fragment")
	}
	return nil
}

// Never let an endpoint from a project file redirect an inherited API key.
// A custom endpoint can be supplied explicitly in the environment or CLI.
func trustedConfigBase(base string) bool {
	switch strings.TrimSuffix(base, "/") {
	case "", fireworksBase, "https://api.openai.com/v1", "https://api.anthropic.com", "https://api.anthropic.com/v1":
		return true
	}
	return slices.ContainsFunc(configVariables["api-base"], func(name string) bool {
		return os.Getenv(name) == base
	})
}

func (d configDefaults) resolve(m *manifest.Manifest, c *projectConfig) (goalSettings, error) {
	s := d.base
	if len(c.values) == 0 {
		return s, nil
	}
	env := projectEnv(m)
	value := func(key string) (string, error) {
		v, err := configValue(key, c.values[key], env)
		if err != nil {
			return "", fmt.Errorf("%s:%d: %s: %w", configPath, c.locations[key]+1, key, err)
		}
		return v, nil
	}
	for _, key := range []string{"trace-llm", "effort", "model", "api-base", "api-key"} {
		raw, present := c.values[key]
		if key == "model" && present && d.flags[key] {
			// An explicit provider switch also detaches the old endpoint and
			// credential. Same-provider model overrides retain those defaults.
			prior, err := value(key)
			oldProvider, _, _ := strings.Cut(prior, "/")
			provider, _, _ := strings.Cut(s.options.Model, "/")
			if err != nil || oldProvider != provider {
				return s, nil
			}
		}
		if !present || d.flags[key] {
			continue
		}
		if s.options.NoModel && (key == "model" || key == "api-base" || key == "api-key") {
			continue
		}
		v, err := value(key)
		if err != nil {
			return s, err
		}
		invalid := func(reason string) error {
			return fmt.Errorf("%s:%d: %s: %s", configPath, c.locations[key]+1, key, reason)
		}
		switch key {
		case "trace-llm":
			if !slices.Contains([]string{"off", "errors", "all"}, v) {
				return s, invalid("expected off, errors or all")
			}
			s.traceMode = v
		case "effort":
			if !slices.Contains([]string{"auto", "low", "medium", "high", "off"}, v) {
				return s, invalid("expected auto, low, medium, high or off")
			}
			s.options.Effort = v
		case "model":
			if strings.ContainsAny(v, " \t\r\n") {
				return s, invalid("expected one provider/model name")
			}
			s.modelSet, s.options.Model, s.options.NoModel = true, v, v == ""
		case "api-base":
			if v == "" && raw != "" {
				return s, fmt.Errorf("%s:%d: api-base %w", configPath, c.locations[key]+1, errConfigUnset)
			}
			if v != "" {
				if err := configEndpoint(v); err != nil {
					return s, invalid(err.Error())
				}
			}
			s.options.APIBase = v
		case "api-key":
			// A one-off provider change must not forward a saved key.
			if d.flags["api-base"] {
				expected, err := value("api-base")
				if err != nil || expected != s.options.APIBase {
					continue
				}
			}
			if v == "" {
				return s, fmt.Errorf("%s:%d: api-key %w", configPath, c.locations[key]+1, errConfigUnset)
			}
			s.options.SetProviderKey(v)
		}
	}
	if !s.options.NoModel && s.options.HasProviderKey() && s.options.Model == "openai/firerouter" && s.options.APIBase == "" && !d.flags["api-base"] {
		// The Fireworks alias is an OpenAI-compatible model name. Keep a
		// saved Fireworks key off the default OpenAI endpoint.
		s.options.APIBase = fireworksBase
	}
	if !d.flags["api-base"] && !trustedConfigBase(s.options.APIBase) {
		key := c.values["api-key"]
		if strings.HasPrefix(key, "$") || key == "" && (os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("ANTHROPIC_API_KEY") != "") {
			return s, fmt.Errorf("%s: export BOUNDARIES_API_BASE or pass --api-base to use environment credentials with a custom endpoint", configPath)
		}
	}
	return s, nil
}
