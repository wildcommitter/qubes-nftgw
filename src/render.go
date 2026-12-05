package main

import (
	"fmt"
	"strings"
)

const (
	TableName = "nftgw"
	// Prefix for kernel log lines, so the Log tab can find them.
	LogPrefix = "nftgw "
)

// Render produces an nft script that atomically replaces table inet nftgw.
//
// Qubes puts every downstream vif in interface group 2. The forward hook runs
// at priority -10, before Qubes' own "qubes" / "qubes-firewall" tables
// (priority 0): a drop here is final, an accept hands the packet on to the
// Qubes chains, so qvm-firewall rules still apply. Only the first packet of
// each new connection is judged; replies ride on conntrack.
func Render(c *Config) (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "table inet %s\n", TableName)
	fmt.Fprintf(&b, "delete table inet %s\n\n", TableName)
	fmt.Fprintf(&b, "table inet %s {\n", TableName)
	b.WriteString("    chain forward {\n")
	b.WriteString("        type filter hook forward priority -10; policy accept;\n")
	b.WriteString("        iifgroup 2 ct state new jump gwrules\n")
	b.WriteString("    }\n\n")
	b.WriteString("    chain gwrules {\n")
	for i := range c.Rules {
		r := &c.Rules[i]
		if !r.Enabled {
			continue
		}
		b.WriteString("        ")
		b.WriteString(renderRule(r))
		b.WriteString("\n")
	}
	b.WriteString("        counter")
	if c.LogPolicy {
		fmt.Fprintf(&b, ` log prefix "%spolicy-%s: " level info`, LogPrefix, c.Policy)
	}
	fmt.Fprintf(&b, " %s comment \"policy\"\n", c.Policy)
	b.WriteString("    }\n}\n")
	return b.String(), nil
}

func renderRule(r *Rule) string {
	var parts []string
	fam := r.Family()
	if r.Src != "" {
		parts = append(parts, fmt.Sprintf("%s saddr %s", ipKw(fam), set(mustAddrs(r.Src))))
	}
	if r.Dst != "" {
		parts = append(parts, fmt.Sprintf("%s daddr %s", ipKw(fam), set(mustAddrs(r.Dst))))
	}
	switch r.Proto {
	case "tcp", "udp":
		if strings.TrimSpace(r.Ports) != "" {
			ports, _ := parsePorts(r.Ports)
			parts = append(parts, fmt.Sprintf("%s dport %s", r.Proto, set(ports)))
		} else {
			parts = append(parts, "meta l4proto "+r.Proto)
		}
	case "icmp":
		switch fam {
		case 4:
			parts = append(parts, "meta l4proto icmp")
		case 6:
			parts = append(parts, "meta l4proto ipv6-icmp")
		default:
			parts = append(parts, "meta l4proto { icmp, ipv6-icmp }")
		}
	}
	parts = append(parts, "counter")
	if r.Log {
		parts = append(parts, fmt.Sprintf(`log prefix "%s%s-%s: " level info`, LogPrefix, r.ID, r.Action))
	}
	switch r.Action {
	case "reject":
		parts = append(parts, "reject with icmpx type admin-prohibited")
	default:
		parts = append(parts, r.Action)
	}
	// The comment carries the rule id so counters can be mapped back.
	comment := r.ID
	if r.Comment != "" {
		comment += " " + r.Comment
	}
	parts = append(parts, fmt.Sprintf("comment %q", comment))
	return strings.Join(parts, " ")
}

func ipKw(fam int) string {
	if fam == 6 {
		return "ip6"
	}
	return "ip"
}

func mustAddrs(s string) []string {
	a, _ := normAddrs(s)
	return a
}

func set(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return "{ " + strings.Join(items, ", ") + " }"
}
