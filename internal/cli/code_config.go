//go:build darwin || linux

package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

func configInput(line string) (string, bool) {
	command, tail, _ := strings.Cut(strings.TrimSpace(line), " ")
	return strings.TrimSpace(tail), strings.EqualFold(command, "/config")
}

func configAssignment(args string) (key, value string) {
	if prefix, tail, ok := strings.Cut(args, " "); ok && strings.EqualFold(prefix, "set") {
		args = strings.TrimSpace(tail)
	}
	i := strings.IndexAny(args, " :=")
	if i < 0 {
		return configKey(args), ""
	}
	return configKey(args[:i]), strings.TrimSpace(strings.TrimLeft(args[i:], " :="))
}

func secretConfigInput(line string) bool {
	args, ok := configInput(line)
	if !ok {
		return false
	}
	key, _ := configAssignment(args)
	return key == "api-key"
}

// The running worker owns a copy of its settings. Only future launches and
// prompt queries see edits. A saved model never starts a worker by itself.
func (s *codeSession) loadConfig() error {
	c, err := readProjectConfig(s.project)
	if err != nil {
		return err
	}
	resolved, err := s.defaults.resolve(s.project, c)
	if err != nil {
		return err
	}
	s.applyConfig(resolved)
	return nil
}

func (s *codeSession) applyConfig(next goalSettings) {
	next.codeProvider(s.project)
	next.options.DiscoverOnly = s.settings.options.DiscoverOnly
	next.options.Explore = s.settings.options.Explore
	s.settings, s.launchEffort = next, next.options.Effort
	s.configProblem = ""
}

func (s *codeSession) configCommand(args string) error {
	if args == "" || strings.EqualFold(args, "show") {
		s.showConfig()
		return nil
	}
	if s.follow {
		return fmt.Errorf("follow mode is read-only")
	}
	if s.switching != nil {
		return fmt.Errorf("wait for the worker switch or use /cancel-switch first")
	}
	if strings.EqualFold(args, "reload") {
		if err := s.loadConfig(); err != nil {
			return err
		}
		s.showConfig()
		return nil
	}
	c, err := readProjectConfig(s.project)
	if err != nil {
		return err
	}
	changes := make(map[string]string)
	unset := ""
	action, tail, _ := strings.Cut(args, " ")
	switch strings.ToLower(action) {
	case "fireworks":
		if tail != "" {
			return fmt.Errorf("use /config fireworks without arguments")
		}
		changes["model"] = "openai/firerouter"
		changes["api-base"] = "${FIREWORKS_API_URL:-" + fireworksBase + "}"
		changes["api-key"] = "${FIREWORKS_API_KEY:-${OPENAI_API_KEY:-}}"
		if _, ok := c.values["trace-llm"]; !ok {
			changes["trace-llm"] = "errors"
		}
		if _, ok := c.values["effort"]; !ok {
			changes["effort"] = "${BOUNDARIES_EFFORT:-auto}"
		}
	case "unset":
		unset = configKey(tail)
		if unset == "" {
			return fmt.Errorf("use /config unset KEY")
		}
		if _, ok := c.values[unset]; !ok {
			return fmt.Errorf("%s is already unset", unset)
		}
	default:
		key, value := configAssignment(args)
		if key == "" || value == "" || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("use /config set KEY VALUE with %s", strings.Join(configKeys, ", "))
		}
		changes[key] = value
	}
	updated, err := c.edit(changes, unset)
	if err != nil {
		return err
	}
	// Validate the saved defaults without this launch's overrides. A flag
	// such as --effort=high must not hide a typo until the next launch.
	if len(s.defaults.flags) > 0 {
		if _, err := (configDefaults{}).resolve(s.project, updated); err != nil && !errors.Is(err, errConfigUnset) {
			return err
		}
	}
	next, issue := s.defaults.resolve(s.project, updated)
	if issue != nil && !errors.Is(issue, errConfigUnset) {
		return issue
	}
	if err := updated.save(s.project); err != nil {
		return err
	}
	if issue == nil {
		s.applyConfig(next)
	} else {
		s.configProblem = issue.Error()
		s.settings.options.NoModel = true
	}
	s.note("CONFIG", "Saved "+configPath+". Changes apply to the next worker.")
	s.showConfig()
	return nil
}

func (s *codeSession) showConfig() {
	s.landing, s.asking = nil, false
	s.followLatest()
	s.report, s.queryLabel = true, "Project configuration"
	add := func(label, value string) {
		s.panel = append(s.panel, codeLine{phase: label, text: plainCodeText(value)})
	}
	add("QUERY", "Next launch · "+configPath)
	if s.configProblem != "" {
		add("DETAIL", s.configProblem)
	}
	opts := s.settings.options
	model, endpoint, key := opts.Model, opts.APIBase, "not set"
	if opts.NoModel || model == "" {
		model = "local only"
	}
	if endpoint == "" {
		endpoint = "provider default"
	} else if configEndpoint(endpoint) != nil {
		endpoint = "[hidden]"
	}
	if opts.HasProviderKey() || strings.HasPrefix(opts.Model, "openai/") && os.Getenv("OPENAI_API_KEY") != "" ||
		strings.HasPrefix(opts.Model, "anthropic/") && os.Getenv("ANTHROPIC_API_KEY") != "" {
		key = "configured (hidden)"
	}
	values := map[string]string{"model": model, "api-base": endpoint, "api-key": key, "trace-llm": s.settings.traceMode, "effort": s.launchEffort}
	for _, k := range configKeys {
		value := values[k]
		if s.defaults.flags[k] {
			value += " (command line)"
		}
		add(k, value)
	}
	if s.follow {
		add("DETAIL", "Read-only. Use show model for the running worker.")
		return
	}
	add("QUERY", "Edit project defaults")
	add("DETAIL", "Flags take priority. Use show model for the running worker.")
	add("›", "/config fireworks")
	add("›", "/config set effort auto")
	add("›", "/config set trace-llm errors")
	add("›", "/config set model openai/firerouter")
	add("›", "/config set api-base $FIREWORKS_API_URL")
	add("›", "/config set api-key $FIREWORKS_API_KEY")
	add("›", "/config unset effort")
	add("›", "/config reload")
	add("DETAIL", "Use environment references to keep secrets out of the file.")
}
