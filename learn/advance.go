package learn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// Advance runs successive plans and extraction batches within the
// project's configured probe scope. It preserves the first milestone
// requiring more adapter work so it can be reviewed and resumed.
func Advance(ctx context.Context, m *manifest.Manifest, opts Options, focus string, rounds, steps int) error {
	_, err := advance(ctx, m, opts, focus, rounds, steps)
	return err
}

// advance returns the candidates from the last proposal, narrowed to a
// specific behavior when its measurement, adapter, or IR failed.
func advance(ctx context.Context, m *manifest.Manifest, opts Options, focus string, rounds, steps int) ([]string, error) {
	if rounds < 1 {
		return nil, fmt.Errorf("--rounds must be positive")
	}
	if steps < 1 || steps > 16 {
		return nil, fmt.Errorf("--steps must be between 1 and 16")
	}
	if m.Oracle.Probe == nil || m.Oracle.Inventory == nil {
		return nil, fmt.Errorf("advance requires oracle.probe and oracle.inventory in %s", manifest.FileName)
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if opts.Model == "" {
		opts.Model = DefaultModel
	}
	if opts.Effort == "" {
		opts.Effort = "medium"
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if err := checkOraclePin(m, pin); err != nil {
		return nil, err
	}
	c, err := refreshedContract(m, pin)
	if err != nil {
		return nil, err
	}
	path := m.Path(m.Oracle.Inventory.Contract)
	if err := c.Save(path); err != nil {
		return nil, err
	}
	targets := m.TargetNames()
	opts.FromPlan = true
	var pending []string
	resume := "advance"
	if len(opts.goalSymbols) > 0 {
		resume = "goal"
		if opts.progress != nil {
			resume = "work"
		}
	}
	for index := range rounds {
		round := index + 1
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fmt.Fprintf(opts.Out, "\nAdvance round %d of %d\n", round, rounds)
		before := implementedSymbols(c, targets)
		planning := opts
		if len(opts.goalSymbols) > 1 {
			var inInventory []string
			for _, symbol := range c.Symbols {
				if slices.Contains(opts.goalSymbols, symbol.ID) &&
					(symbol.Kind == "func" || symbol.Kind == "method") && plannedOnAllTargets(symbol, targets) {
					inInventory = append(inInventory, symbol.ID)
				}
			}
			if len(inInventory) > 0 {
				planning.goalSymbols = inInventory
			}
		}
		if err := ProposeMilestoneContext(ctx, m, planning, focus, steps); err != nil {
			var failure *behaviorError
			if errors.As(err, &failure) {
				pending = []string{failure.symbol}
			}
			return pending, fmt.Errorf("plan round %d: %w", round, err)
		}
		proposal, err := loadProposal(m, pin.Digest)
		if err != nil {
			return nil, err
		}
		err = Expand(ctx, m, opts, len(proposal.Candidates))
		if errors.Is(err, errMilestoneNeedsProbe) && (len(opts.goalSymbols) > 0 || opts.discovery != nil) && m.Goal != nil && m.Goal.AdapterRepair != nil {
			if candidate := repairCandidate(proposal, c, m.Goal.AdapterRepair.Prepare != nil); candidate != nil {
				if err := repairAdapter(ctx, m, opts, pin, c, candidate); err != nil {
					var failure *behaviorError
					if !errors.As(err, &failure) {
						return nil, err
					}
					if opts.adapterFeedback != nil {
						reason := err.Error()
						opts.adapterFeedback[candidate.Symbol] = reason[:min(len(reason), 2048)]
					}
					return []string{candidate.Symbol}, err
				}
				delete(opts.adapterFeedback, candidate.Symbol)
				c, err = refreshedContract(m, pin)
				if err != nil {
					return nil, err
				}
				if err := writeProposal(m, proposal, c); err != nil {
					return nil, err
				}
				err = Expand(ctx, m, opts, len(proposal.Candidates))
			}
		}
		if err != nil && !errors.Is(err, errMilestoneNeedsProbe) {
			var failure *behaviorError
			if errors.As(err, &failure) {
				return []string{failure.symbol}, fmt.Errorf("learn round %d: %w", round, err)
			}
			return nil, fmt.Errorf("learn round %d: %w", round, err)
		}
		c, err = contract.Load(path)
		if err != nil {
			return nil, err
		}
		implemented := implementedSymbols(c, targets)
		pending = pending[:0]
		progress := false
		for _, candidate := range proposal.Candidates {
			if !implemented[candidate.Symbol] {
				pending = append(pending, candidate.Symbol)
			} else if !before[candidate.Symbol] {
				progress = true
			}
		}
		if len(pending) > 0 {
			if opts.progress == nil {
				fmt.Fprintf(opts.Out, "Paused at %s. Review the inventory and probe work in docs/NEXT-MILESTONE.md, then rerun %s.\n", strings.Join(pending, ", "), resume)
			}
			return pending, nil
		}
		if !progress {
			if opts.discovery != nil {
				return nil, fmt.Errorf("the proposal did not produce a new verified binding")
			}
			fmt.Fprintln(opts.Out, "Paused because this round produced no new verified bindings.")
			return nil, nil
		}
	}
	fmt.Fprintf(opts.Out, "Finished %d extraction round(s).\n", rounds)
	return nil, nil
}

func implementedSymbols(c *contract.Contract, targets []string) map[string]bool {
	implemented := make(map[string]bool)
	for _, symbol := range c.Symbols {
		complete := len(targets) > 0
		for _, target := range targets {
			claim := symbol.Targets[target]
			if claim == nil || claim.Status != contract.Implemented {
				complete = false
				break
			}
		}
		if complete {
			implemented[symbol.ID] = true
		}
	}
	return implemented
}
