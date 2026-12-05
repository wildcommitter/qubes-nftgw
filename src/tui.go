package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ---- styles ---------------------------------------------------------------

var (
	cAccent  = lipgloss.Color("#7D56F4")
	cAccent2 = lipgloss.Color("#B79CFF")
	cGreen   = lipgloss.Color("#3DDC97")
	cRed     = lipgloss.Color("#FF5F87")
	cAmber   = lipgloss.Color("#FFB454")
	cDim     = lipgloss.AdaptiveColor{Light: "#9A9A9A", Dark: "#5C5C6E"}
	cText    = lipgloss.AdaptiveColor{Light: "#1A1A2E", Dark: "#E6E6F0"}
	cSel     = lipgloss.AdaptiveColor{Light: "#E8E0FF", Dark: "#2A2440"}

	sTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFFFFF")).
		Background(cAccent).Padding(0, 1)
	sSubtitle = lipgloss.NewStyle().Foreground(cAccent2).Padding(0, 1)
	sTab      = lipgloss.NewStyle().Foreground(cDim).Padding(0, 2).
			Border(lipgloss.NormalBorder(), false, false, true, false).BorderForeground(cSel)
	sTabOn = lipgloss.NewStyle().Foreground(cText).Bold(true).Padding(0, 2).
		Border(lipgloss.NormalBorder(), false, false, true, false).BorderForeground(cAccent)
	sHead   = lipgloss.NewStyle().Foreground(cAccent2).Bold(true)
	sDimTxt = lipgloss.NewStyle().Foreground(cDim)
	sRow    = lipgloss.NewStyle().Foreground(cText)
	sSelRow = lipgloss.NewStyle().Background(cSel).Foreground(cText).Bold(true)
	sKey    = lipgloss.NewStyle().Foreground(cAccent2).Bold(true)
	sOK     = lipgloss.NewStyle().Foreground(cGreen)
	sErr    = lipgloss.NewStyle().Foreground(cRed).Bold(true)
	sWarn   = lipgloss.NewStyle().Foreground(cAmber).Bold(true)
	sBox    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cAccent).Padding(1, 2)
	sLabel  = lipgloss.NewStyle().Foreground(cDim).Width(11)
	sLabelF = lipgloss.NewStyle().Foreground(cAccent2).Bold(true).Width(11)
)

func badge(text string, bg lipgloss.TerminalColor) string {
	return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#101018")).
		Background(bg).Padding(0, 1).Render(text)
}

func actionBadge(a string) string {
	switch a {
	case "accept":
		return badge("ACCEPT", cGreen)
	case "drop":
		return badge(" DROP ", cRed)
	default:
		return badge("REJECT", cAmber)
	}
}

// ---- model ----------------------------------------------------------------

const (
	tabRules = iota
	tabConns
	tabLog
)

var tabNames = []string{"Rules", "Connections", "Log"}

type tickMsg struct{}

type dataMsg struct {
	counters map[string]Counter
	loaded   bool
	conns    []Conn
	connsErr error
	logs     []LogEntry
}

type form struct {
	idx     int // -1 = new rule
	rule    Rule
	focus   int
	inputs  [4]textinput.Model // src, dst, ports, comment
	err     string
	confirm bool
}

const (
	fAction = iota
	fProto
	fSrc
	fDst
	fPorts
	fComment
	fEnabled
	fLog
	fCount
)

type model struct {
	path    string
	dryRun  bool
	cfg     *Config // staged
	applied *Config // last loaded/applied

	tab    int
	cursor [3]int
	offset [3]int
	w, h   int

	counters map[string]Counter
	loaded   bool
	conns    []Conn
	connsErr error
	logs     []LogEntry

	form       *form
	confirmDel bool
	confirmQ   bool
	showHelp   bool
	status     string
	statusErr  bool
}

func newModel(path string, cfg *Config, dryRun bool) model {
	return model{path: path, dryRun: dryRun, cfg: cfg.Clone(), applied: cfg.Clone(), w: 100, h: 30}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.fetch(), tick())
}

func tick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m model) fetch() tea.Cmd {
	tab, dry := m.tab, m.dryRun
	return func() tea.Msg {
		d := dataMsg{}
		if dry {
			return d
		}
		d.counters, d.loaded, _ = Counters()
		switch tab {
		case tabConns:
			d.conns, d.connsErr = Conns()
		case tabLog:
			d.logs, _ = Logs(300)
		}
		return d
	}
}

func (m *model) setStatus(s string, isErr bool) {
	m.status, m.statusErr = s, isErr
}

func (m model) dirty() bool { return !m.cfg.Equal(m.applied) }

// ---- update ---------------------------------------------------------------

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		return m, tea.Batch(m.fetch(), tick())
	case dataMsg:
		m.counters, m.loaded = msg.counters, msg.loaded
		if m.tab == tabConns {
			m.conns, m.connsErr = msg.conns, msg.connsErr
		}
		if m.tab == tabLog {
			m.logs = msg.logs
		}
		m.clamp()
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.form != nil {
			return m.updateForm(msg)
		}
		return m.updateMain(msg)
	}
	return m, nil
}

func (m model) listLen(tab int) int {
	switch tab {
	case tabRules:
		return len(m.cfg.Rules)
	case tabConns:
		return len(m.conns)
	default:
		return len(m.logs)
	}
}

func (m *model) clamp() {
	for t := 0; t < 3; t++ {
		n := m.listLen(t)
		if m.cursor[t] >= n {
			m.cursor[t] = n - 1
		}
		if m.cursor[t] < 0 {
			m.cursor[t] = 0
		}
		rows := m.bodyRows()
		if m.cursor[t] < m.offset[t] {
			m.offset[t] = m.cursor[t]
		}
		if m.cursor[t] >= m.offset[t]+rows {
			m.offset[t] = m.cursor[t] - rows + 1
		}
		if m.offset[t] < 0 {
			m.offset[t] = 0
		}
	}
}

// bodyRows: rows available for list items (title, tabs, header, footer...).
func (m model) bodyRows() int {
	r := m.h - 10
	if r < 3 {
		r = 3
	}
	return r
}

func (m model) updateMain(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()

	if m.confirmQ {
		m.confirmQ = false
		if k == "y" || k == "Y" {
			return m, tea.Quit
		}
		m.setStatus("quit cancelled", false)
		return m, nil
	}
	if m.confirmDel {
		m.confirmDel = false
		if (k == "y" || k == "Y") && len(m.cfg.Rules) > 0 {
			i := m.cursor[tabRules]
			label := m.cfg.Rules[i].Label()
			m.cfg.Rules = append(m.cfg.Rules[:i], m.cfg.Rules[i+1:]...)
			m.clamp()
			m.setStatus(fmt.Sprintf("deleted %q (not applied yet: press A)", label), false)
		} else {
			m.setStatus("delete cancelled", false)
		}
		return m, nil
	}
	if m.showHelp {
		m.showHelp = false
		return m, nil
	}

	switch k {
	case "q", "esc":
		if m.dirty() {
			m.confirmQ = true
			m.setStatus("unapplied changes, quit anyway? (y/N)", true)
			return m, nil
		}
		return m, tea.Quit
	case "?":
		m.showHelp = true
		return m, nil
	case "tab", "right", "l":
		m.tab = (m.tab + 1) % 3
		return m, m.fetch()
	case "shift+tab", "left", "h":
		m.tab = (m.tab + 2) % 3
		return m, m.fetch()
	case "1", "2", "3":
		m.tab = int(k[0] - '1')
		return m, m.fetch()
	case "up", "k":
		m.cursor[m.tab]--
		m.clamp()
		return m, nil
	case "down", "j":
		m.cursor[m.tab]++
		m.clamp()
		return m, nil
	case "pgup":
		m.cursor[m.tab] -= m.bodyRows()
		m.clamp()
		return m, nil
	case "pgdown":
		m.cursor[m.tab] += m.bodyRows()
		m.clamp()
		return m, nil
	case "home", "g":
		m.cursor[m.tab] = 0
		m.clamp()
		return m, nil
	case "end", "G":
		m.cursor[m.tab] = m.listLen(m.tab) - 1
		m.clamp()
		return m, nil
	case "A":
		return m.apply()
	case "R":
		cfg, err := LoadConfig(m.path)
		if err != nil {
			m.setStatus("reload: "+err.Error(), true)
			return m, nil
		}
		m.cfg, m.applied = cfg.Clone(), cfg.Clone()
		m.clamp()
		m.setStatus("reloaded "+m.path, false)
		return m, nil
	case "p":
		if m.cfg.Policy == "drop" {
			m.cfg.Policy = "accept"
		} else {
			m.cfg.Policy = "drop"
		}
		m.setStatus("policy → "+strings.ToUpper(m.cfg.Policy)+" (press A to apply)", false)
		return m, nil
	case "L":
		m.cfg.LogPolicy = !m.cfg.LogPolicy
		m.setStatus(fmt.Sprintf("log policy hits: %v (press A to apply)", m.cfg.LogPolicy), false)
		return m, nil
	}

	switch m.tab {
	case tabRules:
		return m.updateRules(k)
	case tabConns:
		if k == "a" && len(m.conns) > 0 {
			c := m.conns[m.cursor[tabConns]]
			return m.openForm(-1, prefill(c.Proto, c.Src, c.Dst, c.Dport)), nil
		}
	case tabLog:
		if k == "a" && len(m.logs) > 0 {
			e := m.logs[m.cursor[tabLog]]
			return m.openForm(-1, prefill(e.Proto, e.Src, e.Dst, e.Dport)), nil
		}
	}
	return m, nil
}

func prefill(proto, src, dst, dport string) Rule {
	r := Rule{ID: NewID(), Enabled: true, Action: "accept", Proto: "any", Src: src, Dst: dst}
	switch proto {
	case "tcp", "udp":
		r.Proto, r.Ports = proto, dport
	case "icmp", "icmpv6", "ipv6-icmp":
		r.Proto = "icmp"
	}
	return r
}

func (m model) updateRules(k string) (tea.Model, tea.Cmd) {
	n := len(m.cfg.Rules)
	i := m.cursor[tabRules]
	switch k {
	case "n", "a", "insert":
		r := Rule{ID: NewID(), Enabled: true, Action: "accept", Proto: "tcp"}
		return m.openForm(-1, r), nil
	case "e", "enter":
		if n > 0 {
			return m.openForm(i, m.cfg.Rules[i]), nil
		}
	case "d", "delete", "x":
		if n > 0 {
			m.confirmDel = true
			m.setStatus(fmt.Sprintf("delete rule %q? (y/N)", m.cfg.Rules[i].Label()), true)
		}
	case " ":
		if n > 0 {
			m.cfg.Rules[i].Enabled = !m.cfg.Rules[i].Enabled
			m.setStatus("toggled (press A to apply)", false)
		}
	case "K", "shift+up":
		if i > 0 {
			m.cfg.Rules[i], m.cfg.Rules[i-1] = m.cfg.Rules[i-1], m.cfg.Rules[i]
			m.cursor[tabRules]--
			m.clamp()
		}
	case "J", "shift+down":
		if i < n-1 {
			m.cfg.Rules[i], m.cfg.Rules[i+1] = m.cfg.Rules[i+1], m.cfg.Rules[i]
			m.cursor[tabRules]++
			m.clamp()
		}
	case "c":
		if n > 0 {
			r := m.cfg.Rules[i]
			r.ID = NewID()
			m.cfg.Rules = append(m.cfg.Rules[:i+1], append([]Rule{r}, m.cfg.Rules[i+1:]...)...)
			m.cursor[tabRules]++
			m.clamp()
			m.setStatus("duplicated (press A to apply)", false)
		}
	}
	return m, nil
}

func (m model) apply() (tea.Model, tea.Cmd) {
	if m.dryRun {
		script, err := Render(m.cfg)
		if err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		if err := SaveConfig(m.path, m.cfg); err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		m.applied = m.cfg.Clone()
		m.setStatus(fmt.Sprintf("dry run: saved %s (%d lines of nft, not loaded)", m.path, strings.Count(script, "\n")), false)
		return m, nil
	}
	if err := Apply(m.cfg, m.path); err != nil {
		m.setStatus("apply failed: "+err.Error(), true)
		return m, nil
	}
	m.applied = m.cfg.Clone()
	m.setStatus("applied and saved ✓", false)
	return m, m.fetch()
}

// ---- form -----------------------------------------------------------------

func (m model) openForm(idx int, r Rule) model {
	f := &form{idx: idx, rule: r}
	vals := []string{r.Src, r.Dst, r.Ports, r.Comment}
	ph := []string{"any  (10.137.0.15, 10.137.0.0/24, …)", "any  (1.1.1.1, 192.168.1.0/24, …)", "any  (443 · 80,443 · 6000-6010)", "what this rule is for"}
	for j := range f.inputs {
		ti := textinput.New()
		ti.Prompt = ""
		ti.Placeholder = ph[j]
		ti.CharLimit = 200
		if j == 3 {
			ti.CharLimit = maxComment
		}
		ti.Width = 44
		ti.SetValue(vals[j])
		f.inputs[j] = ti
	}
	if idx < 0 && (r.Src != "" || r.Dst != "") {
		f.focus = fComment // prefilled from a connection / log entry
	}
	m.form = f
	m.syncFocus()
	return m
}

func (m *model) syncFocus() {
	for j := range m.form.inputs {
		if fSrc+j == m.form.focus {
			m.form.inputs[j].Focus()
		} else {
			m.form.inputs[j].Blur()
		}
	}
}

func cycle(list []string, cur string, d int) string {
	for i, x := range list {
		if x == cur {
			return list[(i+d+len(list))%len(list)]
		}
	}
	return list[0]
}

func (m model) updateForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.form
	k := msg.String()
	switch k {
	case "esc":
		m.form = nil
		m.setStatus("edit cancelled", false)
		return m, nil
	case "tab", "down":
		f.focus = (f.focus + 1) % fCount
		m.syncFocus()
		return m, nil
	case "shift+tab", "up":
		f.focus = (f.focus + fCount - 1) % fCount
		m.syncFocus()
		return m, nil
	case "enter", "ctrl+s":
		r := f.rule
		r.Src = strings.TrimSpace(f.inputs[0].Value())
		r.Dst = strings.TrimSpace(f.inputs[1].Value())
		r.Ports = strings.TrimSpace(f.inputs[2].Value())
		r.Comment = strings.TrimSpace(f.inputs[3].Value())
		if r.Proto != "tcp" && r.Proto != "udp" && r.Ports != "" {
			f.err = "ports need protocol tcp or udp"
			return m, nil
		}
		if err := r.Validate(); err != nil {
			f.err = err.Error()
			return m, nil
		}
		// store normalised values
		if a, err := normAddrs(r.Src); err == nil {
			r.Src = strings.Join(a, ", ")
		}
		if a, err := normAddrs(r.Dst); err == nil {
			r.Dst = strings.Join(a, ", ")
		}
		if r.Ports != "" {
			p, _ := parsePorts(r.Ports)
			r.Ports = strings.Join(p, ",")
		}
		if f.idx < 0 {
			at := m.cursor[tabRules] + 1
			if len(m.cfg.Rules) == 0 {
				at = 0
			}
			m.cfg.Rules = append(m.cfg.Rules[:at], append([]Rule{r}, m.cfg.Rules[at:]...)...)
			m.tab = tabRules
			m.cursor[tabRules] = at
			m.setStatus("rule added (press A to apply)", false)
		} else {
			m.cfg.Rules[f.idx] = r
			m.setStatus("rule updated (press A to apply)", false)
		}
		m.form = nil
		m.clamp()
		return m, nil
	}

	switch f.focus {
	case fAction, fProto, fEnabled, fLog:
		d := 0
		switch k {
		case "left", "h":
			d = -1
		case "right", "l", " ":
			d = 1
		}
		if d != 0 {
			switch f.focus {
			case fAction:
				f.rule.Action = cycle(Actions, f.rule.Action, d)
			case fProto:
				f.rule.Proto = cycle(Protos, f.rule.Proto, d)
			case fEnabled:
				f.rule.Enabled = !f.rule.Enabled
			case fLog:
				f.rule.Log = !f.rule.Log
			}
			f.err = ""
		}
		return m, nil
	default:
		j := f.focus - fSrc
		var cmd tea.Cmd
		f.inputs[j], cmd = f.inputs[j].Update(msg)
		f.err = ""
		return m, cmd
	}
}

// ---- view -----------------------------------------------------------------

func (m model) View() string {
	var b strings.Builder
	b.WriteString(m.viewHeader())
	b.WriteString("\n")
	b.WriteString(m.viewTabs())
	b.WriteString("\n\n")

	switch {
	case m.form != nil:
		b.WriteString(m.viewForm())
	case m.showHelp:
		b.WriteString(viewHelp())
	default:
		switch m.tab {
		case tabRules:
			b.WriteString(m.viewRules())
		case tabConns:
			b.WriteString(m.viewConns())
		case tabLog:
			b.WriteString(m.viewLog())
		}
	}

	// pin the footer to the bottom
	body := b.String()
	lines := strings.Count(body, "\n")
	if pad := m.h - lines - 3; pad > 0 {
		body += strings.Repeat("\n", pad)
	}
	return body + "\n" + m.viewStatus() + "\n" + m.viewKeys()
}

func (m model) viewHeader() string {
	left := sTitle.Render("◆ nftgw") + sSubtitle.Render("Qubes NAT gateway firewall")
	var badges []string
	if m.dryRun {
		badges = append(badges, badge("DRY RUN", cAmber))
	} else if m.loaded {
		badges = append(badges, badge("● LIVE", cGreen))
	} else {
		badges = append(badges, badge("○ NOT LOADED", cRed))
	}
	if m.dirty() {
		badges = append(badges, badge("UNAPPLIED", cAmber))
	}
	pol := badge("policy "+strings.ToUpper(m.cfg.Policy), cRed)
	if m.cfg.Policy == "accept" {
		pol = badge("policy ACCEPT", cGreen)
	}
	badges = append(badges, pol)
	right := strings.Join(badges, " ")
	gap := m.w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m model) viewTabs() string {
	var parts []string
	for i, n := range tabNames {
		label := fmt.Sprintf("%d %s", i+1, n)
		if i == m.tab {
			parts = append(parts, sTabOn.Render(label))
		} else {
			parts = append(parts, sTab.Render(label))
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Bottom, parts...)
}

type col struct {
	title string
	w     int
}

// fit truncates or pads s to exactly w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) > w {
		if w == 1 {
			return "…"
		}
		return string(r[:w-1]) + "…"
	}
	return s + strings.Repeat(" ", w-len(r))
}

// flexCols gives the leftover width to the last column.
func (m model) flexCols(cols []col) []col {
	used := 0
	for _, c := range cols[:len(cols)-1] {
		used += c.w + 1
	}
	last := m.w - used - 2
	if last < 10 {
		last = 10
	}
	cols[len(cols)-1].w = last
	return cols
}

func headerRow(cols []col) string {
	var p []string
	for _, c := range cols {
		p = append(p, fit(c.title, c.w))
	}
	return " " + sHead.Render(strings.Join(p, " "))
}

func (m model) viewRules() string {
	cols := m.flexCols([]col{{"#", 3}, {"on", 3}, {"action", 8}, {"proto", 5},
		{"source", 20}, {"destination", 22}, {"ports", 12}, {"log", 3}, {"pkts", 7}, {"bytes", 7}, {"comment", 0}})
	var b strings.Builder
	b.WriteString(headerRow(cols) + "\n")

	rows := m.bodyRows() - 1 // keep a line for the policy row
	if len(m.cfg.Rules) == 0 {
		b.WriteString(sDimTxt.Render("   no rules yet: press n to add one") + "\n")
	}
	end := m.offset[tabRules] + rows
	if end > len(m.cfg.Rules) {
		end = len(m.cfg.Rules)
	}
	for i := m.offset[tabRules]; i < end; i++ {
		r := m.cfg.Rules[i]
		on := "✔"
		if !r.Enabled {
			on = "·"
		}
		lg := ""
		if r.Log {
			lg = "✎"
		}
		ctr, has := m.counters[r.ID]
		pk, by := "", ""
		if has {
			pk, by = fmt.Sprint(ctr.Packets), humanBytes(ctr.Bytes)
		}
		cells := []string{fit(fmt.Sprint(i+1), cols[0].w), fit(on, cols[1].w), "",
			fit(r.Proto, cols[3].w), fit(orAny(r.Src), cols[4].w), fit(orAny(r.Dst), cols[5].w),
			fit(orAny(r.Ports), cols[6].w), fit(lg, cols[7].w), fit(pk, cols[8].w), fit(by, cols[9].w),
			fit(r.Comment, cols[10].w)}
		style := sRow
		if !r.Enabled {
			style = sDimTxt
		}
		sel := i == m.cursor[tabRules]
		if sel {
			style = sSelRow
		}
		ab := actionBadge(r.Action) + " "
		if !r.Enabled {
			ab = sDimTxt.Render(fit(" "+strings.ToUpper(r.Action), cols[2].w)) + " "
		}
		left := style.Render(" " + strings.Join(cells[:2], " ") + " ")
		right := style.Render(strings.Join(cells[3:], " "))
		if sel {
			left = sSelRow.Render("▸" + strings.Join(cells[:2], " ") + " ")
		}
		b.WriteString(left + ab + right + "\n")
	}

	// policy row
	ctr := m.counters["policy"]
	pol := badge(" DROP ", cRed)
	if m.cfg.Policy == "accept" {
		pol = badge("ACCEPT", cGreen)
	}
	lg := ""
	if m.cfg.LogPolicy {
		lg = "✎"
	}
	tail := strings.Join([]string{fit("—", cols[3].w), fit("everything else", cols[4].w+cols[5].w+cols[6].w+2),
		fit(lg, cols[7].w), fit(fmt.Sprint(ctr.Packets), cols[8].w), fit(humanBytes(ctr.Bytes), cols[9].w),
		fit("default policy (p toggles, L logs)", cols[10].w)}, " ")
	b.WriteString(sDimTxt.Render(" "+fit("*", cols[0].w)+" "+fit("", cols[1].w)+" ") + pol + " " + sDimTxt.Render(tail) + "\n")
	return b.String()
}

func orAny(s string) string {
	if s == "" {
		return "any"
	}
	return s
}

func (m model) viewConns() string {
	cols := m.flexCols([]col{{"", 1}, {"proto", 5}, {"state", 12}, {"source", 26}, {"sport", 6}, {"destination", 26}, {"dport", 0}})
	var b strings.Builder
	b.WriteString(headerRow(cols) + "\n")
	if m.dryRun {
		return b.String() + sDimTxt.Render("   (dry run: no live data)") + "\n"
	}
	if m.connsErr != nil {
		return b.String() + sErr.Render("   "+m.connsErr.Error()) + "\n"
	}
	if len(m.conns) == 0 {
		return b.String() + sDimTxt.Render("   no tracked connections") + "\n"
	}
	end := m.offset[tabConns] + m.bodyRows()
	if end > len(m.conns) {
		end = len(m.conns)
	}
	for i := m.offset[tabConns]; i < end; i++ {
		c := m.conns[i]
		mark := " "
		if c.Downstream {
			mark = "⇄"
		}
		line := strings.Join([]string{fit(mark, cols[0].w), fit(c.Proto, cols[1].w), fit(c.State, cols[2].w),
			fit(c.Src, cols[3].w), fit(c.Sport, cols[4].w), fit(c.Dst, cols[5].w), fit(c.Dport, cols[6].w)}, " ")
		if i == m.cursor[tabConns] {
			b.WriteString(sSelRow.Render("▸"+line) + "\n")
		} else if c.Downstream {
			b.WriteString(sRow.Render(" "+line) + "\n")
		} else {
			b.WriteString(sDimTxt.Render(" "+line) + "\n")
		}
	}
	return b.String()
}

func (m model) viewLog() string {
	cols := m.flexCols([]col{{"time", 8}, {"verdict", 22}, {"in", 8}, {"proto", 5}, {"source", 26}, {"destination", 26}, {"dport", 0}})
	var b strings.Builder
	b.WriteString(headerRow(cols) + "\n")
	if m.dryRun {
		return b.String() + sDimTxt.Render("   (dry run: no live data)") + "\n"
	}
	if len(m.logs) == 0 {
		return b.String() + sDimTxt.Render("   nothing logged yet: enable ✎ on a rule, or L to log the policy") + "\n"
	}
	end := m.offset[tabLog] + m.bodyRows()
	if end > len(m.logs) {
		end = len(m.logs)
	}
	for i := m.offset[tabLog]; i < end; i++ {
		e := m.logs[i]
		tag := m.describeTag(e.Tag)
		line := strings.Join([]string{fit(e.Time, cols[0].w), fit(tag, cols[1].w), fit(e.In, cols[2].w), fit(e.Proto, cols[3].w),
			fit(e.Src, cols[4].w), fit(e.Dst, cols[5].w), fit(e.Dport, cols[6].w)}, " ")
		switch {
		case i == m.cursor[tabLog]:
			b.WriteString(sSelRow.Render("▸"+line) + "\n")
		case strings.HasSuffix(e.Tag, "drop") || strings.HasSuffix(e.Tag, "reject"):
			b.WriteString(lipgloss.NewStyle().Foreground(cRed).Render(" "+line) + "\n")
		default:
			b.WriteString(sOK.Render(" "+line) + "\n")
		}
	}
	return b.String()
}

// describeTag turns "3fa9c2d1-drop" into "drop · <comment>".
func (m model) describeTag(tag string) string {
	id, verdict, _ := strings.Cut(tag, "-")
	if id == "policy" {
		return verdict + " · policy"
	}
	for _, r := range m.cfg.Rules {
		if r.ID == id {
			return verdict + " · " + r.Label()
		}
	}
	return tag
}

func (m model) viewForm() string {
	f := m.form
	title := "New rule"
	if f.idx >= 0 {
		title = fmt.Sprintf("Edit rule %d", f.idx+1)
	}
	label := func(i int, s string) string {
		if f.focus == i {
			return sLabelF.Render("▸ " + s)
		}
		return sLabel.Render("  " + s)
	}
	chooser := func(i int, list []string, cur string) string {
		var p []string
		for _, x := range list {
			if x == cur {
				if f.focus == i {
					p = append(p, badge(x, cAccent2))
				} else {
					p = append(p, sRow.Bold(true).Render("["+x+"]"))
				}
			} else {
				p = append(p, sDimTxt.Render(" "+x+" "))
			}
		}
		return strings.Join(p, " ")
	}
	check := func(i int, v bool, desc string) string {
		box := "[ ]"
		if v {
			box = "[x]"
		}
		st := sRow
		if f.focus == i {
			st = sKey
		}
		return st.Render(box) + " " + sDimTxt.Render(desc)
	}
	field := func(i int) string {
		st := lipgloss.NewStyle().Border(lipgloss.NormalBorder(), false, false, true, false).BorderForeground(cDim)
		if f.focus == i {
			st = st.BorderForeground(cAccent)
		}
		return st.Render(f.inputs[i-fSrc].View())
	}
	rows := []string{
		sHead.Render(title) + sDimTxt.Render("   matches the first packet of a new connection from a downstream qube"),
		"",
		label(fAction, "Action") + chooser(fAction, Actions, f.rule.Action),
		label(fProto, "Protocol") + chooser(fProto, Protos, f.rule.Proto),
		label(fSrc, "Source") + field(fSrc),
		label(fDst, "Dest") + field(fDst),
		label(fPorts, "Ports") + field(fPorts),
		label(fComment, "Comment") + field(fComment),
		label(fEnabled, "Enabled") + check(fEnabled, f.rule.Enabled, "rule is active"),
		label(fLog, "Log") + check(fLog, f.rule.Log, "write matches to the Log tab"),
		"",
	}
	if f.err != "" {
		rows = append(rows, sErr.Render("✗ "+f.err))
	} else {
		rows = append(rows, sDimTxt.Render("addresses: IP, CIDR or comma list · empty = any"))
	}
	return sBox.Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
}

func viewHelp() string {
	k := func(key, desc string) string { return sKey.Render(fit(key, 14)) + sRow.Render(desc) }
	rows := []string{
		sHead.Render("How it works"),
		sRow.Render("Every new connection a downstream qube opens is checked against the rules, top to bottom."),
		sRow.Render("The first match decides. No match → the default policy. Replies are allowed by conntrack."),
		sRow.Render("Accepted traffic still passes Qubes' own firewall (qvm-firewall) afterwards."),
		sRow.Render("Edits are staged: nothing changes until you press A (nft -c checks the ruleset first)."),
		"",
		sHead.Render("Keys"),
		k("↑↓ / j k", "move"),
		k("tab / 1 2 3", "switch tab"),
		k("n", "new rule"),
		k("enter / e", "edit rule"),
		k("space", "enable / disable rule"),
		k("c", "duplicate rule"),
		k("K / J", "move rule up / down"),
		k("d", "delete rule"),
		k("p", "toggle default policy (drop / accept)"),
		k("L", "log packets that hit the policy"),
		k("a", "(Connections / Log tab) make a rule from the selected entry"),
		k("A", "apply + save"),
		k("R", "discard staged changes, reload from disk"),
		k("q", "quit"),
		"",
		sDimTxt.Render("press any key to close"),
	}
	return sBox.Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
}

func (m model) viewStatus() string {
	if m.status == "" {
		return ""
	}
	if m.statusErr {
		return " " + sWarn.Render(m.status)
	}
	return " " + sOK.Render(m.status)
}

func (m model) viewKeys() string {
	k := func(key, desc string) string { return sKey.Render(key) + sDimTxt.Render(" "+desc) }
	var items []string
	switch {
	case m.form != nil:
		items = []string{k("tab/↑↓", "field"), k("←→/space", "choose"), k("enter", "save"), k("esc", "cancel")}
	case m.tab == tabRules:
		items = []string{k("n", "new"), k("enter", "edit"), k("space", "on/off"), k("K/J", "move"), k("d", "del"),
			k("p", "policy"), k("A", "apply"), k("?", "help"), k("q", "quit")}
	default:
		items = []string{k("↑↓", "move"), k("a", "make rule"), k("tab", "next tab"), k("A", "apply"), k("?", "help"), k("q", "quit")}
	}
	return " " + strings.Join(items, sDimTxt.Render("  ·  "))
}
