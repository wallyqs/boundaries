package synthesis

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Only these operand shapes fit the single-peer, literal HTTP transport.
// Neither an inventory nor a model supplies probe arguments, file names,
// credentials, a destination or code to the emitter.
type requestOption struct {
	long, short string
	operand     string // empty for switches
	method      string
	header      string
}

var requestOptions = []requestOption{
	{"--head", "-I", "", "HEAD", ""},
	{"--header", "-H", "X-Option-Probe: literal", "GET", "X-Option-Probe"},
	{"--data", "-d", "probe=literal", "POST", ""},
	{"--user-agent", "-A", "option-probe/2.0", "GET", "User-Agent"},
	{"--referer", "-e", "http://probe.invalid/ref", "GET", "Referer"},
	{"--range", "-r", "2-8", "GET", "Range"},
	{"--get", "-G", "", "GET", ""},
	{"--path-as-is", "", "", "GET", ""},
	{"--data-raw", "", "text=literal", "POST", ""},
	{"--data-binary", "", "binary=literal", "POST", ""},
	{"--data-ascii", "", "ascii=literal", "POST", ""},
	{"--data-urlencode", "", "name=two words!", "POST", ""},
	{"--json", "", "{\"probe\":true}", "POST", ""},
	{"--url-query", "", "query=literal", "GET", ""},
}

func requestRule(id string) (requestOption, bool) {
	for _, rule := range requestOptions {
		if rule.long == id {
			return rule, true
		}
	}
	return requestOption{}, false
}

// RequestOptionScope describes the claim a passing comparison supports.
// A literal POST says nothing about reading an @file.
func RequestOptionScope(id string) string {
	rule, ok := requestRule(id)
	if !ok {
		return ""
	}
	switch id {
	case "--get":
		return "HTTP GET with literal data"
	case "--path-as-is":
		return "HTTP GET with dot segments"
	case "--url-query":
		return "HTTP GET with a literal query"
	}
	if id == "--header" {
		return "HTTP GET with a literal custom header"
	}
	if rule.header != "" {
		return "HTTP GET with literal " + rule.header
	}
	if rule.operand != "" {
		return "HTTP " + rule.method + " with a literal body"
	}
	return "HTTP " + rule.method
}

// RequestOptionCandidates matches advertised spellings to the measured
// argv of the bound request function or a reusable probe of the same
// operand shape. A flag-like value, error, or unrelated function is not
// evidence. Fresh process comparisons decide what can be published.
func RequestOptionCandidates(m *manifest.Manifest, request, digest string) ([]string, error) {
	if request == "" || m.Oracle.Inventory == nil || m.Oracle.Inventory.Contract == "" {
		return nil, nil
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil {
		return nil, err
	}
	if c.Oracle.Digest != digest {
		return nil, fmt.Errorf("option inventory does not match the oracle pin")
	}
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return nil, err
	}
	return measuredOptions(c, cases, request), nil
}

func measuredOptions(c *contract.Contract, cases []*conformance.Case, request string) []string {
	seen := map[string]bool{}
	literalPost := false
	for _, test := range cases {
		var args, wire []string
		if test.Function != request || len(test.Args) != 1 || json.Unmarshal(test.Args[0], &args) != nil ||
			json.Unmarshal(test.Expected, &wire) != nil || len(wire) != 1 || !strings.Contains(wire[0], " HTTP/1.1\r\nHost: ") {
			continue
		}
		for i := 0; i < len(args); i++ {
			var found bool
			for _, rule := range requestOptions {
				if args[i] != rule.long && (rule.short == "" || args[i] != rule.short) {
					continue
				}
				if rule.operand != "" {
					i++
					if i >= len(args) {
						break
					}
					if rule.method == "POST" && i == 1 && len(args) == 3 && !strings.HasPrefix(args[i], "@") &&
						strings.HasPrefix(args[2], "http://") && strings.HasPrefix(wire[0], "POST ") {
						literalPost = true
					}
				}
				seen[rule.long], found = true, true
				break
			}
			// Never guess the arity of an unknown option.
			if !found {
				break
			}
		}
	}
	var ids []string
	for _, s := range c.Symbols {
		if s == nil || s.Kind != "option" {
			continue
		}
		rule, ok := requestRule(s.ID)
		if !ok {
			continue
		}
		if rule.short != "" && !strings.HasPrefix(s.Signature+" ", rule.short+", "+rule.long+" ") {
			continue
		}
		// A measured literal POST permits a new trial of another trusted
		// POST spelling with a matching operand. Never infer an effect or
		// enable arbitrary flags from the placeholder alone.
		if !seen[s.ID] && !(literalPost && rule.method == "POST" && s.Signature == rule.long+" <data>") {
			continue
		}
		ids = append(ids, rule.long)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// The argv adapter only checks arity and lowers aliases at option
// positions. A value that looks like a flag must pass through unchanged.
type requestGrammar struct {
	Aliases            []struct{ Long, Short string }
	Switches, Literals []string
}

func (p *CLIProgram) requestGrammar() (requestGrammar, error) {
	var g requestGrammar
	for i, id := range p.RequestOptions {
		rule, ok := requestRule(id)
		if !ok || p.Profile.Request == "" || i > 0 && id <= p.RequestOptions[i-1] {
			return g, fmt.Errorf("invalid or duplicate request option %q", id)
		}
		flag := id
		if rule.short != "" {
			g.Aliases = append(g.Aliases, struct{ Long, Short string }{id, rule.short})
			flag = rule.short
		}
		switch flag {
		case "-I", "-H", "-d": // Part of the original HTTP profile.
		default:
			if rule.operand == "" {
				g.Switches = append(g.Switches, flag)
			} else {
				g.Literals = append(g.Literals, flag)
			}
		}
	}
	return g, nil
}

// Each spelling gets a process observation. Never run an argument taken
// directly from the inventory or saved JSON.
func (p *CLIProgram) optionChecks() []CLICheck {
	var checks []CLICheck
	for _, id := range p.RequestOptions {
		rule, ok := requestRule(id)
		if !ok {
			continue
		}
		checks = append(checks, CLICheck{Option: id, Name: "HTTP option " + rule.long})
		if rule.short != "" {
			checks = append(checks, CLICheck{Option: id, Name: "HTTP option " + rule.short})
		}
	}
	return checks
}

func optionProbe(name string) (requestOption, []string, bool) {
	flag, ok := strings.CutPrefix(name, "HTTP option ")
	if !ok || flag == "" {
		return requestOption{}, nil, false
	}
	for _, r := range requestOptions {
		if flag != r.long && flag != r.short {
			continue
		}
		args := []string{flag}
		if r.operand != "" {
			args = append(args, r.operand)
		}
		if r.long == "--get" {
			args = append(args, "-d", "query=literal")
		}
		return r, args, true
	}
	return requestOption{}, nil, false
}

// Require a distinguishing observable even if both binaries silently
// accept an unknown option. Exact bytes still come from the oracle.
func (r requestOption) observed(req *http.Request, path string, body []byte) bool {
	if r.long == "--url-query" || r.long == "--get" {
		return strings.HasPrefix(req.RequestURI, path+"&") && strings.Contains(req.RequestURI, "query=literal")
	}
	if req.RequestURI != path {
		return false
	}
	if r.header != "" {
		value := r.operand
		switch r.header {
		case "X-Option-Probe":
			value = "literal"
		case "Range":
			value = "bytes=" + value
		}
		return req.Header.Get(r.header) == value
	}
	return r.method != "POST" || len(body) > 0
}
