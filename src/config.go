package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DefaultConfigPath is persisted across AppVM reboots through Qubes bind-dirs.
const DefaultConfigPath = "/etc/nftgw/rules.json"

// Config is the whole firewall for traffic forwarded on behalf of downstream qubes.
type Config struct {
	Version int `json:"version"`
	// Policy for new forwarded connections that match no rule: "accept" or "drop".
	Policy string `json:"policy"`
	// LogPolicy logs packets that fall through to the policy.
	LogPolicy bool   `json:"log_policy"`
	Rules     []Rule `json:"rules"`
}

// Rule matches the first packet of a new forwarded connection.
type Rule struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	Action  string `json:"action"` // accept | drop | reject
	Src     string `json:"src"`    // "" = any; IP, CIDR or comma list
	Dst     string `json:"dst"`    // "" = any; IP, CIDR or comma list
	Proto   string `json:"proto"`  // any | tcp | udp | icmp
	Ports   string `json:"ports"`  // "" = any; "443", "80,443", "6000-6010" (tcp/udp only)
	Log     bool   `json:"log"`
	Comment string `json:"comment"`
}

var (
	Actions = []string{"accept", "drop", "reject"}
	Protos  = []string{"any", "tcp", "udp", "icmp"}
)

const maxComment = 64

func NewID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// DefaultConfig: drop by default, allow DNS to the Qubes resolvers and ping.
func DefaultConfig() *Config {
	return &Config{
		Version: 1,
		Policy:  "drop",
		Rules: []Rule{
			{ID: NewID(), Enabled: true, Action: "accept", Dst: "10.139.1.1,10.139.1.2", Proto: "udp", Ports: "53", Comment: "DNS (Qubes resolvers)"},
			{ID: NewID(), Enabled: true, Action: "accept", Dst: "10.139.1.1,10.139.1.2", Proto: "tcp", Ports: "53", Comment: "DNS over TCP"},
			{ID: NewID(), Enabled: true, Action: "accept", Proto: "icmp", Comment: "ping"},
			{ID: NewID(), Enabled: false, Action: "accept", Proto: "tcp", Ports: "80,443", Comment: "web (enable to allow)"},
		},
	}
}

// LockdownConfig is applied at boot when the config can't be loaded:
// only DNS gets through, so a broken file fails closed.
func LockdownConfig() *Config {
	c := DefaultConfig()
	c.Rules = c.Rules[:2]
	c.LogPolicy = true
	return c
}

func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i := range c.Rules {
		if c.Rules[i].ID == "" {
			c.Rules[i].ID = NewID()
		}
	}
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

// SaveConfig writes atomically (temp file + rename).
func SaveConfig(path string, c *Config) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rules-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (c *Config) Clone() *Config {
	n := *c
	n.Rules = append([]Rule(nil), c.Rules...)
	return &n
}

func (c *Config) Equal(o *Config) bool {
	a, _ := json.Marshal(c)
	b, _ := json.Marshal(o)
	return string(a) == string(b)
}

func (c *Config) Validate() error {
	if c.Policy != "accept" && c.Policy != "drop" {
		return fmt.Errorf("policy must be accept or drop, not %q", c.Policy)
	}
	seen := map[string]bool{}
	for i := range c.Rules {
		r := &c.Rules[i]
		if seen[r.ID] {
			return fmt.Errorf("rule %d: duplicate id %q", i+1, r.ID)
		}
		seen[r.ID] = true
		if err := r.Validate(); err != nil {
			return fmt.Errorf("rule %d (%s): %w", i+1, r.Label(), err)
		}
	}
	return nil
}

func (r *Rule) Label() string {
	if r.Comment != "" {
		return r.Comment
	}
	return r.ID
}

func (r *Rule) Validate() error {
	if !isHexID(r.ID) {
		return fmt.Errorf("bad id %q", r.ID)
	}
	if !contains(Actions, r.Action) {
		return fmt.Errorf("action must be one of %s", strings.Join(Actions, ", "))
	}
	if !contains(Protos, r.Proto) {
		return fmt.Errorf("protocol must be one of %s", strings.Join(Protos, ", "))
	}
	sf, err := addrFamily(r.Src)
	if err != nil {
		return fmt.Errorf("source: %w", err)
	}
	df, err := addrFamily(r.Dst)
	if err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	if sf != 0 && df != 0 && sf != df {
		return errors.New("source and destination mix IPv4 and IPv6")
	}
	if strings.TrimSpace(r.Ports) != "" {
		if r.Proto != "tcp" && r.Proto != "udp" {
			return errors.New("ports need protocol tcp or udp")
		}
		if _, err := parsePorts(r.Ports); err != nil {
			return fmt.Errorf("ports: %w", err)
		}
	}
	if len(r.Comment) > maxComment {
		return fmt.Errorf("comment longer than %d characters", maxComment)
	}
	for _, ch := range r.Comment {
		if ch < 0x20 || ch > 0x7e || ch == '"' || ch == '\\' {
			return errors.New(`comment: printable ASCII only, no " or \`)
		}
	}
	return nil
}

// Family returns 4, 6 or 0 (any) for the rule's addresses.
func (r *Rule) Family() int {
	if f, _ := addrFamily(r.Src); f != 0 {
		return f
	}
	f, _ := addrFamily(r.Dst)
	return f
}

// splitList splits "a, b,c" into trimmed non-empty items.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// normAddrs returns canonical address/prefix strings.
func normAddrs(s string) ([]string, error) {
	var out []string
	for _, item := range splitList(s) {
		if strings.Contains(item, "/") {
			p, err := netip.ParsePrefix(item)
			if err != nil {
				return nil, fmt.Errorf("%q is not an IP or CIDR", item)
			}
			out = append(out, p.Masked().String())
		} else {
			a, err := netip.ParseAddr(item)
			if err != nil || a.Zone() != "" {
				return nil, fmt.Errorf("%q is not an IP or CIDR", item)
			}
			out = append(out, a.Unmap().String())
		}
	}
	return out, nil
}

func addrFamily(s string) (int, error) {
	items, err := normAddrs(s)
	if err != nil {
		return 0, err
	}
	fam := 0
	for _, it := range items {
		f := 4
		if strings.Contains(it, ":") {
			f = 6
		}
		if fam != 0 && f != fam {
			return 0, errors.New("mixes IPv4 and IPv6")
		}
		fam = f
	}
	return fam, nil
}

// parsePorts returns canonical "N" / "N-M" items.
func parsePorts(s string) ([]string, error) {
	items := splitList(s)
	if len(items) == 0 {
		return nil, errors.New("empty")
	}
	var out []string
	for _, it := range items {
		lo, hi, isRange := strings.Cut(it, "-")
		a, err := port(lo)
		if err != nil {
			return nil, err
		}
		if !isRange {
			out = append(out, strconv.Itoa(a))
			continue
		}
		b, err := port(hi)
		if err != nil {
			return nil, err
		}
		if a > b {
			return nil, fmt.Errorf("range %q is backwards", it)
		}
		out = append(out, fmt.Sprintf("%d-%d", a, b))
	}
	return out, nil
}

func port(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("%q is not a port (1-65535)", s)
	}
	return n, nil
}

func isHexID(s string) bool {
	if len(s) < 4 || len(s) > 16 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
