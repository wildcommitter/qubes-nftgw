// nftgw: a terminal UI for the firewall of a Qubes NAT gateway qube.
//
//	nftgw               interactive TUI (root)
//	nftgw apply         load the saved rules (used at boot)
//	nftgw render        print the nft script for the saved rules
//	nftgw off           remove the nftgw table (forwarded traffic unfiltered by nftgw)
//	nftgw status        print the counters (--brief: JSON for the tray)
//	nftgw tray          tray icon (autostarted in gateway qubes); click opens the TUI
//	nftgw open          open the TUI in a terminal window (unless it's already open)
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

var version = "dev"

func main() {
	fl := flag.NewFlagSet("nftgw", flag.ExitOnError)
	path := fl.String("config", DefaultConfigPath, "rules file")
	dry := fl.Bool("dry-run", false, "TUI only: save the file but never call nft")
	boot := fl.Bool("boot", false, "apply: if the config is broken, load a DNS-only lockdown ruleset instead")
	brief := fl.Bool("brief", false, "status: one line of JSON (used by the tray)")
	anywhere := fl.Bool("anywhere", false, "tray: show the icon even in a qube that doesn't provide network")
	fl.Usage = func() {
		fmt.Fprintf(os.Stderr, "nftgw %s: firewall TUI for a Qubes NAT gateway\n\n", version)
		fmt.Fprintf(os.Stderr, "usage: nftgw [flags] [tui|apply|render|off|status|tray|open]\n\n")
		fl.PrintDefaults()
	}
	args := os.Args[1:]
	cmd := "tui"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	_ = fl.Parse(args)

	o := opts{dry: *dry, boot: *boot, brief: *brief, anywhere: *anywhere}
	if err := run(cmd, *path, o); err != nil {
		fmt.Fprintln(os.Stderr, "nftgw:", err)
		os.Exit(1)
	}
}

func loadOrDefault(path string) (*Config, error) {
	c, err := LoadConfig(path)
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultConfig(), nil
	}
	return c, err
}

type opts struct {
	dry, boot, brief, anywhere bool
}

func run(cmd, path string, o opts) error {
	dry, boot := o.dry, o.boot
	switch cmd {
	case "tui":
		if !dry && os.Geteuid() != 0 {
			return errors.New("needs root to change the firewall: run 'sudo nftgw' (or --dry-run to try it)")
		}
		if !dry {
			lock, err := lockUI()
			if err != nil {
				fmt.Fprintln(os.Stderr, "nftgw:", err)
				time.Sleep(2 * time.Second) // readable before the terminal closes
				os.Exit(1)
			}
			defer lock.Close()
		}
		c, err := loadOrDefault(path)
		if err != nil {
			return err
		}
		_, err = tea.NewProgram(newModel(path, c, dry), tea.WithAltScreen()).Run()
		return err

	case "apply":
		c, err := loadOrDefault(path)
		if err != nil {
			if !boot {
				return err
			}
			fmt.Fprintf(os.Stderr, "nftgw: %v\nnftgw: loading the DNS-only lockdown ruleset\n", err)
			script, rerr := Render(LockdownConfig())
			if rerr != nil {
				return rerr
			}
			if rerr := runNft(script, false); rerr != nil {
				return rerr
			}
			return err // still fail the unit, so it shows up in systemctl
		}
		script, err := Render(c)
		if err != nil {
			return err
		}
		if err := runNft(script, false); err != nil {
			return err
		}
		fmt.Printf("nftgw: loaded %d rules, policy %s\n", len(c.Rules), c.Policy)
		return nil

	case "render":
		c, err := loadOrDefault(path)
		if err != nil {
			return err
		}
		script, err := Render(c)
		if err != nil {
			return err
		}
		fmt.Print(script)
		return nil

	case "off":
		return Off()

	case "tray":
		return runTray(path, o.anywhere)

	case "open":
		return openUI()

	case "status":
		if o.brief {
			out, _ := json.Marshal(briefStatus())
			fmt.Println(string(out))
			return nil
		}
		ctr, loaded, err := Counters()
		if err != nil {
			return err
		}
		if !loaded {
			fmt.Println("nftgw table not loaded")
			return nil
		}
		c, _ := loadOrDefault(path)
		label := map[string]string{"policy": "policy"}
		if c != nil {
			for _, r := range c.Rules {
				label[r.ID] = r.Label()
			}
		}
		ids := make([]string, 0, len(ctr))
		for id := range ctr {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			fmt.Printf("%-10s %10d pkts %10s  %s\n", id, ctr[id].Packets, humanBytes(ctr[id].Bytes), label[id])
		}
		return nil
	}
	return fmt.Errorf("unknown command %q", cmd)
}
