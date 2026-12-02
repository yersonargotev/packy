// Command shim stands in for packy on an agent's PATH. It runs the real
// binary at ../lib/pk/packy-bin relative to itself, passes stdin, stdout,
// stderr and the exit status through unchanged, and appends one JSON line per
// call to the file named by PK_CALL_LOG.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

type counter struct {
	w    io.Writer
	n    int64
	tail []byte
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	c.tail = append(c.tail, p[:n]...)
	if len(c.tail) > 4096 {
		c.tail = c.tail[len(c.tail)-4096:]
	}
	return n, err
}

type call struct {
	Argv        []string `json:"argv"`
	Cwd         string   `json:"cwd"`
	Exit        int      `json:"exit"`
	StdoutBytes int64    `json:"stdout_bytes"`
	StderrBytes int64    `json:"stderr_bytes"`
	Ms          int64    `json:"ms"`
	RateLimited bool     `json:"rate_limited,omitempty"`
}

func main() {
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		os.Stderr.WriteString("packy: " + err.Error() + "\n")
		os.Exit(127)
	}
	real := filepath.Join(filepath.Dir(self), "..", "lib", "pk", "packy-bin")
	stdout := &counter{w: os.Stdout}
	stderr := &counter{w: os.Stderr}
	cmd := exec.Command(real, os.Args[1:]...)
	cmd.Args[0] = "packy"
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	start := time.Now()
	exit := 0
	if err := cmd.Start(); err != nil {
		os.Stderr.WriteString("packy: " + err.Error() + "\n")
		exit = 127
	} else {
		go func() {
			for s := range signals {
				_ = cmd.Process.Signal(s)
			}
		}()
		if err := cmd.Wait(); err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				exit = 127
			} else if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				exit = 128 + int(status.Signal())
			} else {
				exit = exitErr.ExitCode()
			}
		}
	}
	record(call{
		Argv: os.Args[1:], Exit: exit, StdoutBytes: stdout.n, StderrBytes: stderr.n,
		Ms:          time.Since(start).Milliseconds(),
		RateLimited: bytes.Contains(append(stdout.tail, stderr.tail...), []byte("rate limit")),
	})
	os.Exit(exit)
}

func record(c call) {
	path := os.Getenv("PK_CALL_LOG")
	if path == "" {
		return
	}
	c.Cwd, _ = os.Getwd()
	if c.Argv == nil {
		c.Argv = []string{}
	}
	line, err := json.Marshal(c)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
