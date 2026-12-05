package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// ---- nft ----------------------------------------------------------------

func runNft(script string, checkOnly bool) error {
	args := []string{"-f", "-"}
	if checkOnly {
		args = append([]string{"-c"}, args...)
	}
	cmd := exec.Command("nft", args...)
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("nft: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// Apply checks the ruleset with nft -c, loads it, then saves the config.
func Apply(c *Config, path string) error {
	script, err := Render(c)
	if err != nil {
		return err
	}
	if err := runNft(script, true); err != nil {
		return err
	}
	if err := runNft(script, false); err != nil {
		return err
	}
	return SaveConfig(path, c)
}

// Off removes the table: forwarded traffic is then only filtered by Qubes.
func Off() error {
	return runNft(fmt.Sprintf("table inet %s\ndelete table inet %s\n", TableName, TableName), false)
}

type Counter struct {
	Packets, Bytes uint64
}

// Counters maps rule id (and "policy") to the live counters.
func Counters() (map[string]Counter, bool, error) {
	out, err := exec.Command("nft", "-j", "list", "chain", "inet", TableName, "gwrules").Output()
	if err != nil {
		return nil, false, nil // table not loaded
	}
	var doc struct {
		Nftables []struct {
			Rule *struct {
				Comment string            `json:"comment"`
				Expr    []json.RawMessage `json:"expr"`
			} `json:"rule"`
		} `json:"nftables"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, true, err
	}
	res := map[string]Counter{}
	for _, it := range doc.Nftables {
		if it.Rule == nil {
			continue
		}
		id, _, _ := strings.Cut(it.Rule.Comment, " ")
		for _, e := range it.Rule.Expr {
			var ce struct {
				Counter *struct {
					Packets uint64 `json:"packets"`
					Bytes   uint64 `json:"bytes"`
				} `json:"counter"`
			}
			if json.Unmarshal(e, &ce) == nil && ce.Counter != nil {
				res[id] = Counter{ce.Counter.Packets, ce.Counter.Bytes}
			}
		}
	}
	return res, true, nil
}

// ---- conntrack ----------------------------------------------------------

type Conn struct {
	Proto, State, Src, Dst, Sport, Dport string
	Downstream                           bool
}

// Conns lists tracked connections, downstream qubes first.
func Conns() ([]Conn, error) {
	out, err := exec.Command("conntrack", "-L").Output()
	if err != nil {
		return nil, fmt.Errorf("conntrack -L failed (root needed?)")
	}
	down := downstreamIPs()
	var conns []Conn
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		c := Conn{Proto: f[0]}
		if f[0] == "tcp" && len(f) > 3 && !strings.Contains(f[3], "=") {
			c.State = f[3]
		}
		for _, kv := range f {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				continue
			}
			// Only the first (original direction) occurrence of each key
			switch {
			case k == "src" && c.Src == "":
				c.Src = v
			case k == "dst" && c.Dst == "":
				c.Dst = v
			case k == "sport" && c.Sport == "":
				c.Sport = v
			case k == "dport" && c.Dport == "":
				c.Dport = v
			}
		}
		c.Downstream = down[c.Src]
		conns = append(conns, c)
	}
	sort.SliceStable(conns, func(i, j int) bool {
		return conns[i].Downstream && !conns[j].Downstream
	})
	return conns, nil
}

// downstreamIPs reads the IPs of connected qubes from QubesDB (best effort).
func downstreamIPs() map[string]bool {
	m := map[string]bool{}
	out, err := exec.Command("qubesdb-read", "/connected-ips").Output()
	if err == nil {
		for _, ip := range strings.Fields(string(out)) {
			m[ip] = true
		}
	}
	out, err = exec.Command("qubesdb-read", "/connected-ips6").Output()
	if err == nil {
		for _, ip := range strings.Fields(string(out)) {
			m[ip] = true
		}
	}
	return m
}

// ---- kernel log ---------------------------------------------------------

type LogEntry struct {
	Time, Tag, In, Src, Dst, Proto, Dport string
}

// Logs returns the most recent nftgw kernel log lines, newest first.
func Logs(n int) ([]LogEntry, error) {
	out, err := exec.Command("journalctl", "-k", "--no-pager", "-o", "short-iso",
		"-n", strconv.Itoa(n*4), "--grep", strings.TrimSpace(LogPrefix)).Output()
	if err != nil && len(out) == 0 {
		return nil, nil // no matches is not an error worth showing
	}
	var res []LogEntry
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		i := strings.Index(line, LogPrefix)
		if i < 0 {
			continue
		}
		e := LogEntry{}
		if sp := strings.IndexByte(line, ' '); sp > 0 {
			e.Time = line[:sp]
			if t := strings.IndexByte(e.Time, 'T'); t >= 0 && len(e.Time) >= t+9 {
				e.Time = e.Time[t+1 : t+9]
			}
		}
		rest := line[i+len(LogPrefix):]
		tag, kvs, _ := strings.Cut(rest, ": ")
		e.Tag = tag
		for _, kv := range strings.Fields(kvs) {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				continue
			}
			switch k {
			case "IN":
				e.In = v
			case "SRC":
				e.Src = v
			case "DST":
				e.Dst = v
			case "PROTO":
				e.Proto = strings.ToLower(v)
			case "DPT":
				e.Dport = v
			}
		}
		res = append(res, e)
	}
	// newest first, at most n
	for l, r := 0, len(res)-1; l < r; l, r = l+1, r-1 {
		res[l], res[r] = res[r], res[l]
	}
	if len(res) > n {
		res = res[:n]
	}
	return res, nil
}

func humanBytes(b uint64) string {
	const u = 1024
	if b < u {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := uint64(u), 0
	for n := b / u; n >= u; n /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.1f%c", float64(b)/float64(div), "KMGTPE"[exp])
}
