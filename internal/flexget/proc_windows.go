//go:build windows

package flexget

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

func (r *Runner) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.ctlPath, args...)
	cmd.WaitDelay = 3 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	return cmd
}

// RecentLogs is not supported on Windows; journald does not exist there.
func RecentLogs(ctx context.Context, unit string, lines int) (string, error) {
	if unit != "flexget.service" && unit != "flintarr.service" {
		return "", fmt.Errorf("unsupported unit %q", unit)
	}
	return "", ErrJournaldUnavailable
}
