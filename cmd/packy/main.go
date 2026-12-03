package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/cli"
)

func main() {
	ctx, stop := terminationContext()
	status := cli.Execute(ctx, app.Options{}, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(status)
}

func terminationContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}
