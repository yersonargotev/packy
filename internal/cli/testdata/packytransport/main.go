package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/cli"
	"github.com/yersonargotev/packy/internal/platform/githubfake"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	client := githubfake.NewClient(os.Getenv("PACKY_GITHUBFAKE_ADDR_FILE"))
	status := cli.Execute(ctx, app.Options{HTTPClient: client, AttestationVerifier: githubfake.AttestationVerifier{}}, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(status)
}
