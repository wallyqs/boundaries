package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"

	"github.com/wallyqs/boundaries.dev/learn"
)

func runGEPA(args []string) error {
	fs := newFlags("gepa")
	corpus := fs.String("corpus", "", "path to an exported IR transcription corpus")
	model := fs.String("model", learn.DefaultModel, "DSPi provider/model name")
	apiBase := fs.String("api-base", "", "provider endpoint override")
	effort := fs.String("effort", "medium", "model reasoning effort")
	budget := fs.Int("max-metric-calls", 20, "GEPA tuning budget, excluding held-out comparison")
	attempts := fs.Int("attempts", 4, "maximum attempts per held-out symbol and prompt")
	check := fs.Bool("check", false, "validate the corpus without making model calls")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *corpus == "" {
		return fmt.Errorf("usage: boundaries gepa --corpus FILE [--check] [--max-metric-calls N]")
	}
	m, err := project()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	report, err := learn.OptimizeIR(ctx, m, learn.Options{
		Model: *model, APIBase: *apiBase, Effort: *effort, MaxAttempts: *attempts, Out: os.Stderr,
	}, *corpus, *budget, *check)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
