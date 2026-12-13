package main

import (
	"context"
	"os/exec"
	"time"
)

func notifyOpenFailure(reason string) {
	path, err := exec.LookPath("notify-send")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Notification delivery is best-effort and never replaces the CLI error.
	_ = exec.CommandContext(ctx, path, openNotificationTitle, reason).Run()
}
