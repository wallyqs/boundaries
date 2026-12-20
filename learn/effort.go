package learn

import (
	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/dspi/dspy"
)

// AutoEffort is a harness policy. Only concrete effort levels go on the wire.
const AutoEffort = "auto"

// Keep this decision local to one module. In particular an inventory pass
// must not lower the effort of a subsequent source investigation.
func (o Options) modelEffort() string {
	if o.Effort != AutoEffort {
		return o.Effort
	}
	switch o.modelStage {
	case "progress", "explore", "inventory", "inputs", "driver-inputs", "measurement":
		return "low"
	default:
		return "medium"
	}
}

// Spend more only after the checker has rejected two complete candidates.
// A malformed response, provider failure or truncation earns no escalation.
// This never adds requests to the task's existing attempt budget.
func (o Options) repairEffort(rejections int) []dspy.Option {
	if o.Effort != AutoEffort || rejections < 2 {
		return nil
	}
	return []dspy.Option{dspy.WithConfig(map[string]any{
		"reasoning": map[string]any{"effort": "high"},
	})}
}

func requestedEffort(config dspi.LMConfig) string {
	if reasoning, ok := config.Reasoning.(*dspi.Map); ok {
		value, _ := reasoning.Get("effort")
		level, _ := value.(string)
		return level
	}
	return ""
}
