package main

// stop / start / restart the person's PortTool (decision 232). A panel killed
// while it talks to an ST-Link leaves the probe stuck until it is unplugged, so
// it is never killed: stop asks it to quit (POST /api/quit), and it waits until
// no probe is mid-command - a flash included - before it exits.

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// panelAddr is the address the running panel recorded (ptpanel/instance.go).
func panelAddr() string {
	var paths []string
	if dir, err := os.UserConfigDir(); err == nil {
		paths = append(paths, filepath.Join(dir, "PortTool", "panel.addr"))
	}
	paths = append(paths, filepath.Join(os.TempDir(), "porttool_panel.addr"))
	for _, p := range paths {
		if b, err := os.ReadFile(p); err == nil && strings.TrimSpace(string(b)) != "" {
			return strings.TrimRight(strings.TrimSpace(string(b)), "/")
		}
	}
	return ""
}

func panelAnswers(addr string) bool {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(addr + "/api/stations")
	if err != nil {
		return false
	}
	r.Body.Close()
	return true
}

// stopPanel asks the running panel to quit and waits until it has.
func stopPanel() error {
	addr := panelAddr()
	if addr == "" || !panelAnswers(addr) {
		ok("no PortTool running")
		return nil
	}
	c := http.Client{Timeout: 5 * time.Second}
	r, err := c.Post(addr+"/api/quit", "application/json", strings.NewReader("{}"))
	if err != nil {
		return fmt.Errorf("could not ask PortTool at %s to stop: %w", addr, err)
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("PortTool at %s refused to stop (%s); it is older than decision 232 - close its window instead", addr, r.Status)
	}
	fmt.Printf("  asked PortTool at %s to stop; it waits until the ST-Link is free\n", addr)
	end := time.Now().Add(100 * time.Second)
	for time.Now().Before(end) {
		time.Sleep(500 * time.Millisecond)
		if !panelAnswers(addr) {
			time.Sleep(500 * time.Millisecond) // the process exits just after the server stops
			ok("PortTool stopped")
			return nil
		}
	}
	return errors.New("PortTool did not stop within 100 s (a flash still running?); not killing it")
}

// startPanel starts Output/bin/<host>/PortTool in its own visible window.
func startPanel() error {
	dir := filepath.Join(repo, "Output", "bin", hostPlatform())
	exe := filepath.Join(dir, "PortTool")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if _, err := os.Stat(exe); err != nil {
		return fmt.Errorf("%s is not built: start.sh tool", exe)
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		// Its own window, detached from this shell ("cmd /c start" does not come up
		// from a non-interactive shell; Start-Process does).
		q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
		cmd = exec.Command("powershell", "-NoProfile", "-Command",
			"Start-Process -FilePath "+q(exe)+" -WorkingDirectory "+q(dir)+" -WindowStyle Normal")
	} else {
		cmd = exec.Command(exe)
		cmd.Dir = dir
	}
	run := cmd.Start // the panel itself: do not wait for it
	if runtime.GOOS == "windows" {
		run = cmd.Run // Start-Process returns once the window is up
	}
	if err := run(); err != nil {
		return err
	}
	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) {
		time.Sleep(500 * time.Millisecond)
		if a := panelAddr(); a != "" && panelAnswers(a) {
			ok("PortTool running at " + a)
			return nil
		}
	}
	return errors.New("PortTool did not come up within 20 s - look at its window")
}
