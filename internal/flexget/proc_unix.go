//go:build unix

package flexget

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

// command creates an isolated process-group command so timeouts kill both flexget-ctl
// and its Python/flexget child cleanly without hanging stdout/stderr pipes.
func (r *Runner) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.ctlPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 3 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process != nil && cmd.Process.Pid > 0 {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	return cmd
}

// RecentLogs reads the last N lines of flexget.service and flintarr.service journal entries.
func RecentLogs(ctx context.Context, unit string, lines int) (string, error) {
	if unit != "flexget.service" && unit != "flintarr.service" {
		return "", fmt.Errorf("unsupported unit %q", unit)
	}
	if lines <= 0 || lines > 300 {
		lines = 100
	}
	if _, err := exec.LookPath("journalctl"); err != nil {
		return "", ErrJournaldUnavailable
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "journalctl", "-u", unit, "-n", fmt.Sprintf("%d", lines), "--no-pager", "-o", "short-iso")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("journalctl: %w", err)
	}
	return string(out), nil
}
