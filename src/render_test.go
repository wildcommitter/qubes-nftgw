package main

import (
	"errors"
	"strings"
	"testing"
)

func TestDefaultConfigRenders(t *testing.T) {
	s, err := Render(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type filter hook forward priority -10; policy accept;",
		"iifgroup 2 ct state new jump gwrules",
		"ip daddr { 10.139.1.1, 10.139.1.2 } udp dport 53 counter accept",
		"meta l4proto { icmp, ipv6-icmp } counter accept",
		`counter drop comment "policy"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "80, 443") {
		t.Error("disabled rule was rendered")
	}
}

func TestRuleRendering(t *testing.T) {
	r := Rule{ID: "abcd1234", Enabled: true, Action: "reject", Src: "10.137.0.15", Dst: "2001:db8::/32",
		Proto: "tcp", Ports: "443, 8000-8010", Log: true, Comment: "test"}
	if err := r.Validate(); err == nil {
		t.Fatal("mixed families should not validate")
	}
	r.Src = "fd09:24ef:4179::a89:f"
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	got := renderRule(&r)
	want := `ip6 saddr fd09:24ef:4179::a89:f ip6 daddr 2001:db8::/32 tcp dport { 443, 8000-8010 } counter log prefix "nftgw abcd1234-reject: " level info reject with icmpx type admin-prohibited comment "abcd1234 test"`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestValidation(t *testing.T) {
	base := Rule{ID: "abcd", Enabled: true, Action: "accept", Proto: "tcp"}
	bad := []func(r *Rule){
		func(r *Rule) { r.Action = "allow" },
		func(r *Rule) { r.Proto = "sctp" },
		func(r *Rule) { r.Src = "10.0.0.300" },
		func(r *Rule) { r.Src = "10.0.0.1; flush ruleset" },
		func(r *Rule) { r.Ports = "0" },
		func(r *Rule) { r.Ports = "70000" },
		func(r *Rule) { r.Ports = "90-80" },
		func(r *Rule) { r.Proto = "icmp"; r.Ports = "80" },
		func(r *Rule) { r.Comment = `x" ; drop` },
		func(r *Rule) { r.Comment = strings.Repeat("a", 65) },
		func(r *Rule) { r.ID = "../x" },
		func(r *Rule) { r.Dst = "10.0.0.1, ::1" },
	}
	for i, mut := range bad {
		r := base
		mut(&r)
		if err := r.Validate(); err == nil {
			t.Errorf("case %d: %+v should be rejected", i, r)
		}
	}
	ok := base
	ok.Src, ok.Dst, ok.Ports = "10.137.0.0/24", "192.168.1.5, 192.168.2.0/23", "22,80-81"
	if err := ok.Validate(); err != nil {
		t.Error(err)
	}
	if got := renderRule(&ok); !strings.Contains(got, "ip daddr { 192.168.1.5, 192.168.2.0/23 }") {
		t.Error(got)
	}
}

func TestLockdown(t *testing.T) {
	s, err := Render(LockdownConfig())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "icmp") || !strings.Contains(s, "dport 53") || !strings.Contains(s, "policy-drop") {
		t.Error(s)
	}
}

func TestTrayState(t *testing.T) {
	c := DefaultConfig()
	s := computeTray(c, nil, BriefStatus{Loaded: true, PolicyHits: 7}, nil, false)
	if !strings.HasSuffix(s.icon, "nftgw-live.svg") || !strings.Contains(s.tooltip, "policy DROP") ||
		!strings.Contains(s.tooltip, "3/4 rules on") || !strings.Contains(s.tooltip, "7 hit the policy") {
		t.Error(s)
	}
	if s := computeTray(c, nil, BriefStatus{}, nil, true); !strings.HasSuffix(s.icon, "nftgw-off.svg") || !strings.Contains(s.tooltip, "editor open") {
		t.Error(s)
	}
	if s := computeTray(nil, errors.New("bad json"), BriefStatus{Loaded: true}, nil, false); !strings.HasSuffix(s.icon, "nftgw-unknown.svg") {
		t.Error(s)
	}
}
