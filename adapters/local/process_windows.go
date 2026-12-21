//go:build windows

package local

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func pathEnvironment(value string) bool {
	return len(value) >= len("PATH=") && strings.EqualFold(value[:len("PATH=")], "PATH=")
}

func programCandidates(path string) []string {
	if filepath.Ext(path) != "" {
		return []string{path}
	}
	return []string{path + ".exe", path + ".com", path + ".bat", path + ".cmd"}
}

func executableFile(path string, info os.FileInfo) bool {
	if !info.Mode().IsRegular() {
		return false
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".com", ".bat", ".cmd":
		return true
	default:
		return false
	}
}

func configureProcess(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return killProcessTree(cmd) }
}

func killProcessTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return os.ErrProcessDone
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run(); err == nil {
		return nil
	}
	// Only the program itself dies here, and its children may run on: a
	// timeout then keeps its unknown effect (#316).
	err := cmd.Process.Kill()
	if err == nil {
		err = errTreeNotKilled
	}
	return err
}

// errTreeNotKilled is a kill that reached the program but not the
// processes it started.
var errTreeNotKilled = errors.New("taskkill failed; only the program was killed")
