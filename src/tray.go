package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// The tray icon is drawn by yad (GtkStatusIcon = XEmbed system tray, which the
// Qubes GUI agent forwards to dom0's panel). nftgw drives it over yad's
// --listen stdin protocol: "icon:<path>", "tooltip:<text>".

const (
	IconDir  = "/usr/share/nftgw/icons"
	LockPath = "/run/nftgw.lock"
)

// ---- single TUI instance ---------------------------------------------------

// lockUI takes an exclusive lock for the lifetime of the TUI, so two windows
// can't edit (and overwrite) the rules at the same time. Keep the file open.
func lockUI() (*os.File, error) {
	f, err := os.OpenFile(LockPath, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("nftgw is already open in another window")
	}
	return f, nil
}

// uiRunning reports whether some TUI holds the lock. Works unprivileged:
// flock on a read-only descriptor is allowed.
func uiRunning() bool {
	f, err := os.Open(LockPath)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

// ---- open: bring the TUI up in a terminal window ----------------------------

func terminalCommand(self string) *exec.Cmd {
	return exec.Command("xterm",
		"-title", "nftgw", "-class", "nftgw",
		"-geometry", "140x36", "-fa", "Monospace", "-fs", "11",
		"-bg", "#14121f", "-fg", "#e6e6f0",
		"-e", "sudo", self)
}

func openUI() error {
	if uiRunning() {
		fmt.Fprintln(os.Stderr, "nftgw: already open")
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		self = "/usr/bin/nftgw"
	}
	cmd := terminalCommand(self)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlive the tray / caller
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting xterm: %w", err)
	}
	return cmd.Process.Release()
}

// ---- brief status (root), consumed by the tray -------------------------------

type BriefStatus struct {
	Loaded     bool   `json:"loaded"`
	PolicyHits uint64 `json:"policy_hits"`
	Error      string `json:"error,omitempty"`
}

func briefStatus() BriefStatus {
	ctr, loaded, err := Counters()
	s := BriefStatus{Loaded: loaded, PolicyHits: ctr["policy"].Packets}
	if err != nil {
		s.Error = err.Error()
	}
	return s
}

// ---- tray --------------------------------------------------------------------

type trayState struct {
	icon, tooltip string
}

// computeTray turns the (unprivileged) config view and the (root) counters
// into an icon and a tooltip.
func computeTray(cfg *Config, cfgErr error, st BriefStatus, stErr error, open bool) trayState {
	var icon string
	var parts []string
	switch {
	case stErr != nil:
		icon = "unknown"
		parts = append(parts, "status unavailable ("+stErr.Error()+")")
	case !st.Loaded:
		icon = "off"
		parts = append(parts, "NOT LOADED: forwarded traffic is not filtered by nftgw")
	default:
		icon = "live"
		parts = append(parts, "LIVE")
	}
	if cfgErr != nil {
		icon = "unknown"
		parts = append(parts, "rules.json: "+cfgErr.Error())
	} else if cfg != nil {
		on := 0
		for _, r := range cfg.Rules {
			if r.Enabled {
				on++
			}
		}
		parts = append(parts, fmt.Sprintf("policy %s", strings.ToUpper(cfg.Policy)),
			fmt.Sprintf("%d/%d rules on", on, len(cfg.Rules)))
	}
	if stErr == nil && st.Loaded {
		parts = append(parts, fmt.Sprintf("%d hit the policy", st.PolicyHits))
	}
	if open {
		parts = append(parts, "editor open")
	} else {
		parts = append(parts, "click to open")
	}
	return trayState{icon: IconDir + "/nftgw-" + icon + ".svg", tooltip: "nftgw · " + strings.Join(parts, " · ")}
}

func fetchBrief(self string) (BriefStatus, error) {
	var st BriefStatus
	var out []byte
	var err error
	if os.Geteuid() == 0 {
		out, err = json.Marshal(briefStatus())
	} else {
		// Counters need CAP_NET_ADMIN; Qubes qubes have passwordless sudo.
		out, err = exec.Command("sudo", "-n", self, "status", "--brief").Output()
	}
	if err != nil {
		return st, errors.New("sudo failed")
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return st, err
	}
	return st, nil
}

func runTray(path string, anywhere bool) error {
	// Only gateway qubes get an icon (not the template, not ordinary qubes).
	if _, err := os.Stat("/var/run/qubes-service/qubes-network"); err != nil && !anywhere {
		return nil
	}
	if _, err := exec.LookPath("yad"); err != nil {
		return errors.New("yad not found (it draws the tray icon)")
	}
	self, err := os.Executable()
	if err != nil {
		self = "/usr/bin/nftgw"
	}
	first := computeTray(nil, nil, BriefStatus{}, errors.New("starting"), false)
	cmd := exec.Command("yad", "--notification", "--listen",
		"--image="+first.icon,
		"--text="+first.tooltip,
		"--command="+self+" open",
		"--menu=Open firewall!"+self+" open|Hide this icon!quit")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	w := bufio.NewWriter(stdin)
	var last trayState
	update := func() error {
		cfg, cfgErr := loadOrDefault(path)
		st, stErr := fetchBrief(self)
		s := computeTray(cfg, cfgErr, st, stErr, uiRunning())
		if s.icon != last.icon {
			fmt.Fprintf(w, "icon:%s\n", s.icon)
		}
		if s.tooltip != last.tooltip {
			// yad reads one command per line
			fmt.Fprintf(w, "tooltip:%s\n", strings.ReplaceAll(s.tooltip, "\n", " "))
		}
		last = s
		return w.Flush()
	}
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		if err := update(); err != nil {
			// yad went away (e.g. "Hide this icon")
			return nil
		}
		select {
		case err := <-done:
			if err != nil && !strings.Contains(err.Error(), "exit status") {
				return err
			}
			return nil
		case <-t.C:
		}
	}
}
