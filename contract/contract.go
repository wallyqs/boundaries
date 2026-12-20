// Package contract tracks the oracle's public surface and what each target
// claims about every symbol: implemented (naming the IR binding),
// unsupported (with a reviewed reason) or planned. Nothing is silently
// missing: a symbol the inventory finds must be classified for every target.
package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/proc"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Contract is ir/contract.json.
type Contract struct {
	Version int       `json:"version"`
	Oracle  OracleRef `json:"oracle"`
	Targets []string  `json:"targets"`
	Symbols []*Symbol `json:"symbols"`
}

// OracleRef names the oracle content the inventory was taken from.
type OracleRef struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

// Symbol is one exported oracle symbol.
type Symbol struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"`
	Signature string            `json:"signature,omitempty"`
	Source    string            `json:"source,omitempty"`
	Line      int               `json:"line,omitempty"`
	Targets   map[string]*Claim `json:"targets"`
}

// Claim is one target's classification of a symbol.
type Claim struct {
	Status  string `json:"status"`
	Binding string `json:"binding,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// Statuses a claim may carry.
const (
	Implemented = "implemented"
	Unsupported = "unsupported"
	Planned     = "planned"
)

// Load reads a contract file.
func Load(path string) (*Contract, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &Contract{}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return c, nil
}

// Save writes a contract file with sorted symbols.
func (c *Contract) Save(path string) error {
	sort.Slice(c.Symbols, func(i, j int) bool { return c.Symbols[i].ID < c.Symbols[j].ID })
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// Seed builds a fresh contract proposal with every symbol planned.
func Seed(symbols []*Symbol, targets []string, oracle OracleRef) *Contract {
	c := &Contract{Version: 1, Oracle: oracle, Targets: append([]string(nil), targets...)}
	sort.Strings(c.Targets)
	for _, s := range symbols {
		s.Targets = map[string]*Claim{}
		for _, t := range c.Targets {
			s.Targets[t] = &Claim{Status: Planned}
		}
		c.Symbols = append(c.Symbols, s)
	}
	sort.Slice(c.Symbols, func(i, j int) bool { return c.Symbols[i].ID < c.Symbols[j].ID })
	return c
}

// Sync merges a fresh inventory into a reviewed contract: new symbols are
// added as planned for every target, symbols the oracle no longer exports
// are reported and removed, and every reviewed classification is kept.
func (c *Contract) Sync(fresh []*Symbol, targets []string, oracle OracleRef) (added, removed []string) {
	have := map[string]*Symbol{}
	for _, s := range c.Symbols {
		have[s.ID] = s
	}
	seen := map[string]bool{}
	for _, f := range fresh {
		seen[f.ID] = true
		if s, ok := have[f.ID]; ok {
			s.Kind, s.Signature, s.Source, s.Line = f.Kind, f.Signature, f.Source, f.Line
			continue
		}
		f.Targets = map[string]*Claim{}
		for _, t := range targets {
			f.Targets[t] = &Claim{Status: Planned}
		}
		c.Symbols = append(c.Symbols, f)
		added = append(added, f.ID)
	}
	var kept []*Symbol
	for _, s := range c.Symbols {
		if seen[s.ID] {
			kept = append(kept, s)
		} else {
			removed = append(removed, s.ID)
		}
	}
	c.Symbols = kept
	for _, s := range c.Symbols {
		for _, t := range targets {
			if s.Targets[t] == nil {
				s.Targets[t] = &Claim{Status: Planned}
				added = append(added, s.ID+" ("+t+")")
			}
		}
	}
	c.Targets = append([]string(nil), targets...)
	sort.Strings(c.Targets)
	c.Oracle = oracle
	sort.Strings(added)
	sort.Strings(removed)
	return added, removed
}

// Check validates the contract against the IR and the current oracle.
func (c *Contract) Check(b *ir.Bundle, targets []string, oracleDigest string) []string {
	var problems []string
	if oracleDigest != "" && c.Oracle.Digest != "" && c.Oracle.Digest != oracleDigest {
		problems = append(problems, "the contract was inventoried from a different oracle than the checkout; run `boundaries contract sync` and review the diff")
	}
	for _, t := range targets {
		found := false
		for _, ct := range c.Targets {
			if ct == t {
				found = true
			}
		}
		if !found {
			problems = append(problems, fmt.Sprintf("target %s is not in the contract; run `boundaries contract sync`", t))
		}
	}
	for _, s := range c.Symbols {
		for _, t := range targets {
			claim := s.Targets[t]
			if claim == nil {
				problems = append(problems, fmt.Sprintf("%s: no classification for %s", s.ID, t))
				continue
			}
			switch claim.Status {
			case Implemented:
				name := strings.TrimPrefix(claim.Binding, "@")
				f := b.Funcs[name]
				if name == "" || f == nil {
					problems = append(problems, fmt.Sprintf("%s (%s): implemented but binding %q is not an IR function", s.ID, t, claim.Binding))
					continue
				}
				if !f.Public() {
					problems = append(problems, fmt.Sprintf("%s (%s): binding @%s is private", s.ID, t, name))
				}
				if ft := f.Targets(); ft != nil && !containsString(ft, t) {
					problems = append(problems, fmt.Sprintf("%s (%s): binding @%s is not compiled for %s", s.ID, t, name, t))
				}
			case Unsupported:
				if strings.TrimSpace(claim.Reason) == "" {
					problems = append(problems, fmt.Sprintf("%s (%s): unsupported needs a reviewed reason", s.ID, t))
				}
			case Planned:
			default:
				problems = append(problems, fmt.Sprintf("%s (%s): unknown status %q (implemented, unsupported or planned)", s.ID, t, claim.Status))
			}
		}
	}
	return problems
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Summary counts claims per target and status.
func (c *Contract) Summary() map[string]map[string]int {
	out := map[string]map[string]int{}
	for _, t := range c.Targets {
		out[t] = map[string]int{Implemented: 0, Unsupported: 0, Planned: 0}
	}
	for _, s := range c.Symbols {
		for t, claim := range s.Targets {
			if out[t] == nil {
				out[t] = map[string]int{}
			}
			out[t][claim.Status]++
		}
	}
	return out
}

// Inventory lists the oracle's public surface as the manifest configures.
func Inventory(m *manifest.Manifest) ([]*Symbol, error) {
	return InventoryContext(context.Background(), m)
}

func InventoryContext(ctx context.Context, m *manifest.Manifest) ([]*Symbol, error) {
	inv := m.Oracle.Inventory
	if inv == nil {
		return nil, fmt.Errorf("oracle.inventory is not configured in %s", manifest.FileName)
	}
	switch inv.Kind {
	case "go":
		return InventoryGo(m.Path(inv.Package), m.Path(m.Oracle.Path))
	case "command":
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		cmd := proc.Command(ctx, inv.Command.Argv[0], inv.Command.Argv[1:]...)
		cmd.Dir = m.Path(inv.Command.Dir)
		cmd.Env = m.OracleEnv()
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("inventory command: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		var symbols []*Symbol
		if err := json.Unmarshal(out, &symbols); err != nil {
			return nil, fmt.Errorf("inventory command output is not a JSON array of symbols: %v", err)
		}
		return symbols, nil
	}
	return nil, fmt.Errorf("unknown inventory kind %q", inv.Kind)
}
