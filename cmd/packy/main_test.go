package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/catalogtransaction"
	"github.com/yersonargotev/packy/internal/testprocess"
)

func TestMain(m *testing.M) {
	if os.Getenv("PACKY_MAIN_UNDER_TEST") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestTerminationSignalsCancelTheRunningCommand(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(signal.String(), func(t *testing.T) {
			env := testprocess.Env(t, "PACKY_MAIN_UNDER_TEST=1")
			home := ""
			for _, value := range env {
				if strings.HasPrefix(value, "HOME=") {
					home = strings.TrimPrefix(value, "HOME=")
				}
			}
			store := filepath.Join(home, ".local", "share", "packy", "catalog", "v2")
			if err := os.MkdirAll(store, 0o700); err != nil {
				t.Fatal(err)
			}
			guard, err := catalogtransaction.Acquire(context.Background(), store)
			if err != nil {
				t.Fatal(err)
			}
			defer guard.Release()

			command := exec.Command(executable, "catalog", "remove", "example/catalog")
			command.Env = env
			var stderr bytes.Buffer
			command.Stderr = &stderr
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- command.Wait() }()
			time.Sleep(200 * time.Millisecond)
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			deadline := time.After(10 * time.Second)
			for {
				select {
				case err := <-done:
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != 1 {
						t.Fatalf("exit = %v, want exit status 1 after cancellation\n%s", err, stderr.String())
					}
					if !strings.Contains(stderr.String(), "context canceled") {
						t.Fatalf("stderr = %q, want the cancelled lock wait", stderr.String())
					}
					return
				case <-ticker.C:
					_ = command.Process.Signal(signal)
				case <-deadline:
					_ = command.Process.Kill()
					t.Fatalf("command ignored %s\n%s", signal, stderr.String())
				}
			}
		})
	}
}
