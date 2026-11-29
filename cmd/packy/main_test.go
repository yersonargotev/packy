package main

import (
	"os"
	"syscall"
	"testing"
	"time"
)

func TestTerminationSignalsCancelTheCommandContextWithoutKillingTheProcess(t *testing.T) {
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(signal.String(), func(t *testing.T) {
			ctx, stop := terminationContext()
			defer stop()
			if err := syscall.Kill(os.Getpid(), signal); err != nil {
				t.Fatal(err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
				t.Fatalf("context ignored %s", signal)
			}
			for range 3 {
				if err := syscall.Kill(os.Getpid(), signal); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
