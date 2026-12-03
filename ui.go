package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type stage int

const (
	stLogin stage = iota
	stSession
	stPick
	stQty
	stConfirm
	stSnipe
)

var (
	gold   = lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	red    = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	green  = lipgloss.NewStyle().Foreground(lipgloss.Color("82"))
	dim    = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	bold   = lipgloss.NewStyle().Bold(true)
	title  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("220")).Padding(0, 1)
	curSty = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("16")).Background(lipgloss.Color("214"))
)

type (
	loginMsg struct {
		err error
	}
	menuMsg struct {
		items []Item
		bal   float64
		err   error
	}
	balMsg struct {
		bal float64
		err error
	}
	evMsg   Event
	tickMsg time.Time
)

type model struct {
	st            stage
	w, h          int
	c             *Client
	idIn, pinIn   string
	field         int
	busy          bool
	err           string
	sess          SessionDef
	win           Window
	items         []Item
	balance       float64
	cursor        int
	step          int
	picked        []*Want
	qty           int
	pendingItem   Item
	eng           *Engine
	cancel        context.CancelFunc
	log           []string
	celebrate     int
	celebText     string
	interval      time.Duration
	exitSummaries []string
}

func newModel(interval time.Duration) model {
	return model{
		c: NewClient(), idIn: os.Getenv("GULA_ID"), pinIn: os.Getenv("GULA_PIN"),
		qty: 1, interval: interval, step: 1,
	}
}

func (m model) Init() tea.Cmd { return tick() }

func tick() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func waitEvent(ch <-chan Event) tea.Cmd {
	return func() tea.Msg { return evMsg(<-ch) }
}

func (m model) doLogin() tea.Cmd {
	c, id, pin := m.c, m.idIn, m.pinIn
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		return loginMsg{c.Login(ctx, id, pin)}
	}
}

func (m model) loadMenu() tea.Cmd {
	c, s := m.c, m.sess
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		items, err := c.Menu(ctx, s.ID, nowIST())
		if err != nil {
			return menuMsg{err: err}
		}
		bal, err := c.Balance(ctx)
		return menuMsg{items: items, bal: bal, err: err}
	}
}

func (m model) loadBalance() tea.Cmd {
	c := m.c
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		b, err := c.Balance(ctx)
		return balMsg{b, err}
	}
}

func (m *model) addLog(s string) {
	m.log = append(m.log, nowIST().Format("15:04:05")+"  "+s)
	if len(m.log) > 200 {
		m.log = m.log[len(m.log)-200:]
	}
}

func (m *model) total() float64 {
	t := 0.0
	for _, w := range m.picked {
		t += w.Item.Price * float64(w.Qty)
	}
	return t
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		if m.celebrate > 0 {
			m.celebrate--
		}
		return m, tick()
	case loginMsg:
		m.busy = false
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.err = ""
		m.sess = DefaultSession(nowIST())
		m.st = stSession
	case menuMsg:
		m.busy = false
		if msg.err != nil && msg.items == nil {
			m.err = msg.err.Error()
			m.st = stSession
			return m, nil
		}
		m.err = ""
		m.items, m.balance = msg.items, msg.bal
		m.cursor, m.step, m.picked = 0, 1, nil
		m.st = stPick
		if len(m.items) == 0 {
			m.err = "Menu is empty — session not published yet. Press r to retry, b to change session."
		}
	case balMsg:
		m.busy = false
		if msg.err == nil {
			m.balance = msg.bal
			m.err = ""
		} else {
			m.err = "balance check failed: " + msg.err.Error()
		}
	case evMsg:
		return m.onEvent(Event(msg))
	case tea.KeyMsg:
		return m.onKey(msg)
	}
	return m, nil
}

func (m model) onEvent(ev Event) (tea.Model, tea.Cmd) {
	switch ev.Kind {
	case EvInfo, EvWarn:
		m.addLog(ev.Msg)
		if ev.Kind == EvWarn && ev.Title != "" {
			go Desktop("Gula: "+ev.Title, ev.Msg, true)
			go PlayMiss()
		}
	case EvBought:
		m.addLog("🎯 " + ev.Msg)
		m.celebrate = 22
		m.celebText = ev.Title
		go Desktop("Gula: "+ev.Title, ev.Msg, true)
		go PlayBought()
	case EvPickup:
		m.addLog("🔔 " + ev.Msg)
		m.celebrate = 14
		m.celebText = ev.Title
		go Desktop("Gula: "+ev.Title, ev.Msg, true)
		go PlayPickup()
	case EvFinished:
		m.addLog("🏆 " + ev.Msg)
		m.celebrate = 30
		m.celebText = "ALL ITEMS SNIPED"
		go Desktop("Gula: all items bought", "Everything on your list is bagged. Go pick it up.", true)
		go PlayBought()
		return m, nil
	case EvExpired:
		m.addLog("⏰ " + ev.Msg)
		go Desktop("Gula: session over", ev.Msg, true)
		return m, nil
	}
	return m, waitEvent(m.eng.Events)
}

func (m model) quit() (tea.Model, tea.Cmd) {
	if m.cancel != nil {
		m.cancel()
	}
	if m.eng != nil {
		s := m.eng.Snapshot()
		for _, w := range s.Wants {
			if w.Bought > 0 {
				m.exitSummaries = append(m.exitSummaries, fmt.Sprintf("%dx %s  (orders: %s)", w.Bought, w.Item.Name, strings.Join(w.Orders, ", ")))
			}
		}
		summaries = m.exitSummaries
	}
	cleanupSounds()
	return m, tea.Quit
}

var summaries []string

func (m model) onKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := k.String()
	if key == "ctrl+c" {
		return m.quit()
	}
	if m.busy {
		return m, nil
	}
	switch m.st {
	case stLogin:
		switch key {
		case "tab", "down", "up":
			m.field = 1 - m.field
		case "enter":
			if m.field == 0 {
				m.field = 1
				break
			}
			if m.idIn == "" || m.pinIn == "" {
				m.err = "enter both Login ID and PIN"
				break
			}
			m.busy, m.err = true, ""
			return m, m.doLogin()
		case "esc":
			return m.quit()
		case "backspace":
			p := &m.idIn
			if m.field == 1 {
				p = &m.pinIn
			}
			if r := []rune(*p); len(r) > 0 {
				*p = string(r[:len(r)-1])
			}
		default:
			if len(k.Runes) > 0 {
				if m.field == 0 {
					m.idIn += string(k.Runes)
				} else {
					m.pinIn += string(k.Runes)
				}
			}
		}
	case stSession:
		switch key {
		case "left", "h", "up", "k":
			m.sess = Sessions[(indexOfSess(m.sess)+len(Sessions)-1)%len(Sessions)]
		case "right", "l", "down", "j", "tab":
			m.sess = Sessions[(indexOfSess(m.sess)+1)%len(Sessions)]
		case "1", "2", "3", "4":
			m.sess = Sessions[key[0]-'1']
		case "enter":
			m.busy, m.err = true, ""
			return m, m.loadMenu()
		case "q", "esc":
			return m.quit()
		}
	case stPick:
		switch key {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.items)-1 {
				m.cursor++
			}
		case "enter":
			if len(m.items) == 0 {
				break
			}
			it := m.items[m.cursor]
			for _, w := range m.picked {
				if w.Item.PID == it.PID {
					m.err = it.Name + " is already on your list"
					return m, nil
				}
			}
			m.err, m.pendingItem, m.qty, m.st = "", it, 1, stQty
		case "s", "n":
			if len(m.picked) == 0 {
				m.err = "pick at least one item first"
				break
			}
			m.err, m.busy = "", true
			m.st = stConfirm
			return m, m.loadBalance()
		case "r":
			m.busy, m.err = true, ""
			return m, m.loadMenu()
		case "b":
			m.st, m.err = stSession, ""
		case "q", "esc":
			return m.quit()
		}
	case stQty:
		switch key {
		case "up", "+", "=", "right", "k", "l":
			if m.qty < 20 {
				m.qty++
			}
		case "down", "-", "left", "j", "h":
			if m.qty > 1 {
				m.qty--
			}
		case "enter":
			m.picked = append(m.picked, &Want{Item: m.pendingItem, Qty: m.qty})
			m.step++
			m.st = stPick
		case "esc", "b":
			m.st = stPick
		case "s":
			m.picked = append(m.picked, &Want{Item: m.pendingItem, Qty: m.qty})
			m.st, m.busy = stConfirm, true
			return m, m.loadBalance()
		default:
			if len(k.Runes) == 1 && k.Runes[0] >= '0' && k.Runes[0] <= '9' {
				n, _ := strconv.Atoi(string(k.Runes))
				if n >= 1 {
					m.qty = n
				}
			}
		}
	case stConfirm:
		switch key {
		case "enter", "y":
			if m.total() > m.balance {
				m.err = fmt.Sprintf("short by ₹%.0f — go back (b) and trim the list", m.total()-m.balance)
				break
			}
			return m.startSnipe()
		case "b", "esc":
			m.st, m.picked, m.step, m.err = stPick, nil, 1, ""
		case "r":
			m.busy = true
			return m, m.loadBalance()
		case "q":
			return m.quit()
		}
	case stSnipe:
		if key == "q" || key == "esc" {
			return m.quit()
		}
	}
	return m, nil
}

func indexOfSess(s SessionDef) int {
	for i, x := range Sessions {
		if x.ID == s.ID {
			return i
		}
	}
	return 0
}

func (m model) startSnipe() (tea.Model, tea.Cmd) {
	now := nowIST()
	m.win = m.sess.WindowOn(now)
	if !now.Before(m.win.Deadline) {
		m.err = fmt.Sprintf("%s ordering closed at %s today", m.sess.Name, m.win.Deadline.Format("15:04"))
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.eng = NewEngine(m.c, m.sess, m.win, m.picked, m.balance, m.interval)
	m.st, m.err = stSnipe, ""
	m.addLog(fmt.Sprintf("armed: %d item(s), polling every ~%s", len(m.picked), m.interval))
	go m.eng.Run(ctx)
	return m, waitEvent(m.eng.Events)
}

// ---------------- views ----------------

func (m model) View() string {
	var b strings.Builder
	b.WriteString(title.Render(" GULA ") + dim.Render("  menu sniper · "+nowIST().Format("Mon 15:04:05 IST")) + "\n\n")
	switch m.st {
	case stLogin:
		b.WriteString(m.viewLogin())
	case stSession:
		b.WriteString(m.viewSession())
	case stPick:
		b.WriteString(m.viewPick())
	case stQty:
		b.WriteString(m.viewQty())
	case stConfirm:
		b.WriteString(m.viewConfirm())
	case stSnipe:
		b.WriteString(m.viewSnipe())
	}
	if m.busy {
		b.WriteString("\n" + gold.Render("… working"))
	}
	if m.err != "" {
		b.WriteString("\n" + red.Render("! "+m.err))
	}
	return b.String() + "\n"
}

func (m model) viewLogin() string {
	f := func(label, val string, on bool, mask bool) string {
		if mask {
			val = strings.Repeat("•", len([]rune(val)))
		}
		cur := ""
		if on {
			cur = "█"
		}
		l := fmt.Sprintf("%-9s", label)
		if on {
			l = curSty.Render(l)
		}
		return l + " " + val + cur
	}
	return bold.Render("Login") + "\n\n" + f("Login ID", m.idIn, m.field == 0, false) + "\n" +
		f("PIN", m.pinIn, m.field == 1, true) + "\n\n" +
		dim.Render("tab: switch field · enter: next/login · esc: quit\n(or set GULA_ID / GULA_PIN env vars)")
}

func (m model) viewSession() string {
	var parts []string
	for _, s := range Sessions {
		w := s.WindowOn(nowIST())
		label := fmt.Sprintf(" %s %s %s-%s ", s.ID, s.Name, w.Open.Format("15:04"), w.End.Format("15:04"))
		if s.ID == m.sess.ID {
			label = curSty.Render(label)
		}
		parts = append(parts, label)
	}
	return fmt.Sprintf("Hi %s. Which session are we sniping?\n\n", gold.Render(m.c.Name)) +
		strings.Join(parts, "  ") + "\n\n" +
		dim.Render("←/→ or 1-4 · enter: load menu · q: quit")
}

func (m model) viewPick() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · wallet %s\n", bold.Render(m.sess.Name+" menu"), gold.Render(fmt.Sprintf("₹%.0f", m.balance)))
	fmt.Fprintf(&b, "%s\n\n", gold.Render(fmt.Sprintf("Select item #%d", m.step)))

	room := m.h - 14 - len(m.picked)
	if room < 5 {
		room = 12
	}
	start := 0
	if m.cursor >= room {
		start = m.cursor - room + 1
	}
	end := min(len(m.items), start+room)
	for i := start; i < end; i++ {
		it := m.items[i]
		stock := green.Render(it.StockLabel())
		if !it.InStock() {
			stock = red.Render("OUT OF STOCK")
		}
		mark := " "
		for _, w := range m.picked {
			if w.Item.PID == it.PID {
				mark = "✓"
			}
		}
		var line string
		if i == m.cursor {
			line = curSty.Render(fmt.Sprintf("› %-34.34s ₹%-5.0f", it.Name, it.Price)) + " "
		} else {
			line = fmt.Sprintf("%s %-34.34s ₹%-5.0f ", mark, it.Name, it.Price)
		}
		b.WriteString(line + stock + "\n")
	}
	if len(m.items) > end {
		b.WriteString(dim.Render(fmt.Sprintf("  … %d more ↓\n", len(m.items)-end)))
	}
	if len(m.picked) > 0 {
		b.WriteString("\n" + bold.Render("Your list:") + "\n")
		for _, w := range m.picked {
			fmt.Fprintf(&b, "  %dx %s  ₹%.0f\n", w.Qty, w.Item.Name, w.Item.Price*float64(w.Qty))
		}
		fmt.Fprintf(&b, "  total ₹%.0f\n", m.total())
	}
	b.WriteString("\n" + dim.Render("↑/↓ move · enter: choose item · s: skip to next stage · r: refresh · b: sessions · q: quit"))
	return b.String()
}

func (m model) viewQty() string {
	it := m.pendingItem
	note := ""
	if it.Limited() && it.InStock() {
		note = dim.Render(fmt.Sprintf("  (only %d in stock right now)", int(it.Stock)))
	}
	return fmt.Sprintf("%s ₹%.0f%s\n\nQuantity:  ◀  %s  ▶   = ₹%.0f\n\n%s",
		bold.Render(it.Name), it.Price, note, gold.Render(strconv.Itoa(m.qty)), it.Price*float64(m.qty),
		dim.Render("↑/↓ or digits · enter: add & pick next item · s: add & finish · esc: cancel"))
}

func (m model) viewConfirm() string {
	var b strings.Builder
	b.WriteString(bold.Render("Snipe list — "+m.sess.Name) + "\n\n")
	for _, w := range m.picked {
		fmt.Fprintf(&b, "  %dx %-34.34s ₹%.0f\n", w.Qty, w.Item.Name, w.Item.Price*float64(w.Qty))
	}
	tot := m.total()
	fmt.Fprintf(&b, "\n  Total  ₹%.0f   Wallet  ₹%.0f\n", tot, m.balance)
	if tot <= m.balance {
		b.WriteString("  " + green.Render(fmt.Sprintf("✔ wallet covers it (₹%.0f to spare)", m.balance-tot)) + "\n")
	} else {
		b.WriteString("  " + red.Render(fmt.Sprintf("✘ short by ₹%.0f", tot-m.balance)) + "\n")
	}
	w := m.sess.WindowOn(nowIST())
	fmt.Fprintf(&b, "\n  Orders open ~%s · sniping stops %s · pickup reminder %s\n",
		w.Open.Format("15:04"), w.Deadline.Format("15:04"), w.Deadline.Add(-pickupWarn).Format("15:04"))
	fmt.Fprintf(&b, "  Poll every ~%s (auto-slows if the server struggles). Each item = its own order, paid on the spot.\n", m.interval)
	b.WriteString("\n" + dim.Render("enter: START SNIPING · b: redo list · r: recheck wallet · q: quit"))
	return b.String()
}

func fmtDur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	h, mi, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm", h, mi)
	}
	return fmt.Sprintf("%02dm%02ds", mi, s)
}

var celebFrames = []string{
	"   ╲   ╱\n    ╲ ╱\n     ╳    HIT!\n    ╱ ╲\n   ╱   ╲",
	"  ╲     ╱\n   ╲   ╱\n     ╳    HIT!\n   ╱   ╲\n  ╱     ╲",
}

var memes = []string{"OH BABY A TRIPLE", "420 NO-SCOPE", "GET REKT", "MOM GET THE CAMERA", "WOW", "SHOTS FIRED", "CLEAN HEADSHOT", "SNIPED"}
var rainbow = []string{"196", "208", "226", "46", "51", "201"}

func (m model) viewSnipe() string {
	s := m.eng.Snapshot()
	var b strings.Builder
	left := s.Deadline.Sub(nowIST())
	fmt.Fprintf(&b, "%s  wallet %s  closes in %s (%s)\n", bold.Render("SNIPING "+m.sess.Name), gold.Render(fmt.Sprintf("₹%.0f", s.Balance)), fmtDur(left), s.Deadline.Format("15:04"))

	for _, w := range s.Wants {
		st := dim.Render(w.Status.String())
		switch w.Status {
		case Done:
			st = green.Render("✔ BAGGED")
		case NoFunds, Halted:
			st = red.Render(w.Status.String())
		case Hunting:
			st = gold.Render("hunting…")
		}
		fmt.Fprintf(&b, "  %-34.34s %d/%d  %s\n", w.Item.Name, w.Bought, w.Qty, st)
	}
	menu := red.Render("menu empty (not open yet)")
	if s.MenuOpen {
		menu = green.Render(fmt.Sprintf("menu live · %d items", s.MenuItems))
	}
	nextIn := time.Until(s.NextPoll)
	fmt.Fprintf(&b, "\n%s · poll #%d · last %s · next in %s · errors %d\n", menu, s.Polls, s.LastLat.Round(time.Millisecond), fmtDur(nextIn), s.Errors)
	if s.LastErr != "" {
		b.WriteString(red.Render("  last error: "+s.LastErr) + "\n")
	}
	if m.celebrate > 0 {
		c := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(rainbow[m.celebrate%len(rainbow)]))
		b.WriteString("\n" + c.Render(celebFrames[m.celebrate%2]) + "\n")
		b.WriteString(c.Render("  ★ "+memes[(m.celebrate/3)%len(memes)]+" ★  ") + gold.Render(m.celebText) + "\n")
	}
	b.WriteString("\n" + bold.Render("Log") + "\n")
	room := m.h - 14 - len(s.Wants)
	if room < 5 {
		room = 8
	}
	lines := m.log
	if len(lines) > room {
		lines = lines[len(lines)-room:]
	}
	for _, l := range lines {
		b.WriteString("  " + l + "\n")
	}
	b.WriteString("\n" + dim.Render("q: quit (bought items stay yours — just go pick them up)"))
	return b.String()
}
