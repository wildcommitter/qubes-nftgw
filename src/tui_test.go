package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func keys(m tea.Model, ks ...string) tea.Model {
	for _, k := range ks {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		case "space":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		m, _ = m.Update(msg)
	}
	return m
}

func typeText(m tea.Model, s string) tea.Model {
	for _, r := range s {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return m
}

func TestTUIFlow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.json")
	var m tea.Model = newModel(path, DefaultConfig(), true)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 130, Height: 30})

	if os.Getenv("SHOW") != "" {
		t.Log("\n" + m.View())
	}

	// New rule: tcp (default) → src, dst, ports, comment
	m = keys(m, "G", "n", "tab", "tab") // focus Source
	m = typeText(m, "10.137.0.15")
	m = keys(m, "tab")
	m = typeText(m, "192.0.2.0/24")
	m = keys(m, "tab")
	m = typeText(m, "443,8000-8010")
	m = keys(m, "tab")
	m = typeText(m, "work qube web")
	if os.Getenv("SHOW") != "" {
		t.Log("\n" + m.View())
	}
	m = keys(m, "enter")
	mm := m.(model)
	if mm.form != nil {
		t.Fatalf("form still open: %s", mm.form.err)
	}
	if n := len(mm.cfg.Rules); n != 5 {
		t.Fatalf("want 5 rules, got %d", n)
	}
	r := mm.cfg.Rules[4]
	if r.Src != "10.137.0.15" || r.Dst != "192.0.2.0/24" || r.Ports != "443,8000-8010" || r.Action != "accept" {
		t.Fatalf("bad rule %+v", r)
	}
	if !mm.dirty() {
		t.Fatal("should be dirty")
	}

	// invalid input keeps the form open with an error
	m = keys(m, "n", "tab", "tab")
	m = typeText(m, "10.0.0.999")
	m = keys(m, "enter")
	if f := m.(model).form; f == nil || !strings.Contains(f.err, "source") {
		t.Fatalf("expected source error, form=%+v", f)
	}
	if os.Getenv("SHOW") != "" {
		t.Log("\n" + m.View())
	}
	m = keys(m, "esc")

	// toggle, move up, policy, delete
	m = keys(m, "space", "K", "p")
	mm = m.(model)
	if mm.cfg.Rules[3].ID != r.ID || mm.cfg.Rules[3].Enabled {
		t.Fatalf("toggle/move failed: %+v", mm.cfg.Rules[3])
	}
	if mm.cfg.Policy != "accept" {
		t.Fatal("policy not toggled")
	}
	m = keys(m, "d", "y")
	if len(m.(model).cfg.Rules) != 4 {
		t.Fatal("delete failed")
	}

	// apply (dry run) saves the file and clears dirty
	m = keys(m, "A")
	mm = m.(model)
	if mm.dirty() || mm.statusErr {
		t.Fatalf("apply: dirty=%v status=%q", mm.dirty(), mm.status)
	}
	if _, err := LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("SHOW") != "" {
		t.Log("\n" + m.View())
		t.Log("\n" + keys(m, "?").View())
	}

	// quitting with unapplied changes asks first
	m = keys(m, "p", "q")
	if !m.(model).confirmQ {
		t.Fatal("expected quit confirmation")
	}
}

func TestPrefillFromLog(t *testing.T) {
	m := newModel("/nonexistent", DefaultConfig(), true)
	m.logs = []LogEntry{{Tag: "policy-drop", Src: "10.137.0.15", Dst: "1.1.1.1", Proto: "tcp", Dport: "853"}}
	m.tab = tabLog
	var tm tea.Model = m
	tm = keys(tm, "a")
	f := tm.(model).form
	if f == nil || f.rule.Proto != "tcp" || f.inputs[2].Value() != "853" || f.inputs[0].Value() != "10.137.0.15" || f.focus != fComment {
		t.Fatalf("bad prefill: %+v", f)
	}
}
