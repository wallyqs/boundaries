// Package proc runs project commands whose compiler or probe may itself
// spawn children. They share their caller's cancellation boundary.
package proc

import (
	"context"
	"os/exec"
	"time"
)

func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second
	if ctx.Done() != nil {
		isolate(cmd)
	}
	return cmd
}
