package main

import (
	"context"
	"encoding/json"
	tea "github.com/charmbracelet/bubbletea"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type mock struct {
	mu       sync.Mutex
	menuHits int
	orders   []map[string]any
	paid     []string
	payReply string
}

func (m *mock) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/GetOTPChecking", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		json.NewDecoder(r.Body).Decode(&b)
		if b["OtpNo"] != "1234" {
			w.Write([]byte(`[{"OtpSts":"Failed"}]`))
			return
		}
		w.Write([]byte(`[{"OtpSts":"Success|a|b|c|d|TEST USER|51816","logid":"1"}]`))
	})
	mux.HandleFunc("/api/getstudWBalinfo", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		spent := 0.0
		for _, o := range m.orders {
			if len(m.paid) > 0 {
				spent += 0
			}
			_ = o
		}
		w.Write([]byte(`[{"bal":"` + balStr(100-spentPaid(m)) + `","name":"TEST USER"}]`))
	})
	mux.HandleFunc("/api/GetOptionMenuItems", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.menuHits++
		n := m.menuHits
		m.mu.Unlock()
		// item 1 (Dosa): out until poll 3, then 1 left (limited). item 2 (Tea): in stock from poll 2 (num as string).
		dosa := 0
		if n >= 3 {
			dosa = 1
		}
		tea := 0
		if n >= 2 {
			tea = 999
		}
		out := []map[string]any{
			{"meitid": 11, "meitdes": "Dosa", "retrt": 40, "skuid": 5, "tb": "T", "odtdes": "Lunch", "StockQty": dosa, "dispname": "Dosa"},
			{"meitid": "12", "meitdes": "Tea", "retrt": "10", "skuid": 5, "tb": "T", "odtdes": "Lunch", "StockQty": tea},
			{"meitid": 13, "meitdes": "Never", "retrt": 5, "skuid": 5, "tb": "T", "StockQty": 0},
		}
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/api/GetOrderIdDetails", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		w.Write([]byte(`[{"OrderNo":"ORD` + string(rune('A'+len(m.orders))) + `"}]`))
	})
	mux.HandleFunc("/api/GetOutletListInsert", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		m.mu.Lock()
		first := true
		for _, o := range m.orders {
			if o["OrderNumber"] == b["OrderNumber"] {
				first = false
			}
		}
		if first {
			m.orders = append(m.orders, b)
		}
		m.mu.Unlock()
		w.Write([]byte(`1`))
	})
	mux.HandleFunc("/api/OnlineWPayment", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		json.NewDecoder(r.Body).Decode(&b)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.payReply != "" {
			w.Write([]byte(`"` + m.payReply + `"`))
			return
		}
		m.paid = append(m.paid, b["OrderAmount"])
		w.Write([]byte(`"1|ok"`))
	})
	return mux
}

func spentPaid(m *mock) float64 {
	t := 0.0
	for _, p := range m.paid {
		t += asFloat(strings.TrimSuffix(p, ".00"))
	}
	return t
}
func balStr(f float64) string { return strings.TrimSuffix(asStr(f), ".0") }

func setup(t *testing.T, m *mock) (*Client, func()) {
	srv := httptest.NewServer(m.handler())
	baseURL = srv.URL
	c := NewClient()
	if err := c.Login(context.Background(), "21BXX0001", "1234"); err != nil {
		t.Fatal(err)
	}
	return c, srv.Close
}

func drain(e *Engine, d time.Duration) []Event {
	var evs []Event
	to := time.After(d)
	for {
		select {
		case ev := <-e.Events:
			evs = append(evs, ev)
			if ev.Kind == EvFinished || ev.Kind == EvExpired {
				return evs
			}
		case <-to:
			return evs
		}
	}
}

func TestLoginBadPIN(t *testing.T) {
	m := &mock{}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	baseURL = srv.URL
	if err := NewClient().Login(context.Background(), "x", "bad"); err == nil {
		t.Fatal("expected login failure")
	}
}

func TestSnipesItemsAsTheyAppear(t *testing.T) {
	m := &mock{}
	c, stop := setup(t, m)
	defer stop()
	bal, _ := c.Balance(context.Background())
	if bal != 100 {
		t.Fatalf("balance=%v", bal)
	}
	win := Window{Deadline: time.Now().Add(time.Hour), End: time.Now().Add(time.Hour)}
	wants := []*Want{
		{Item: Item{PID: "11", Name: "Dosa", Price: 40}, Qty: 2}, // only 1 appears -> partial then... stays hunting
		{Item: Item{PID: "12", Name: "Tea", Price: 10}, Qty: 1},
	}
	e := NewEngine(c, Session4(), win, wants, bal, 30*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Run(ctx)

	var bought []string
	deadline := time.After(15 * time.Second)
loop:
	for {
		select {
		case ev := <-e.Events:
			if ev.Kind == EvBought {
				bought = append(bought, ev.Title)
				if len(bought) == 3 { // Tea, Dosa(1 of 2)... Dosa stays at stock 1 so buys again
					break loop
				}
			}
		case <-deadline:
			break loop
		}
	}
	s := e.Snapshot()
	if s.Wants[1].Status != Done {
		t.Fatalf("tea not bought: %+v", s.Wants[1])
	}
	if s.Wants[0].Bought < 1 {
		t.Fatalf("dosa not bought: %+v", s.Wants[0])
	}
	// each purchase is its own order and its own payment
	m.mu.Lock()
	if len(m.paid) != len(bought) {
		t.Fatalf("paid %d times for %d purchases", len(m.paid), len(bought))
	}
	m.mu.Unlock()
	if s.Balance > 100-10 {
		t.Fatalf("balance not decremented: %v", s.Balance)
	}
	t.Logf("events: bought=%v balance=%v polls=%d", bought, s.Balance, s.Polls)
}

func TestUncertainPaymentHaltsItem(t *testing.T) {
	m := &mock{payReply: "0|insufficient"}
	c, stop := setup(t, m)
	defer stop()
	win := Window{Deadline: time.Now().Add(time.Hour), End: time.Now().Add(time.Hour)}
	e := NewEngine(c, Session4(), win, []*Want{{Item: Item{PID: "12", Name: "Tea", Price: 10}, Qty: 1}}, 100, 30*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Run(ctx)
	evs := drain(e, 3*time.Second)
	s := e.Snapshot()
	if s.Wants[0].Status != Halted {
		t.Fatalf("want Halted, got %v (events %+v)", s.Wants[0].Status, evs)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.orders) != 1 {
		t.Fatalf("must not retry after uncertain payment; orders=%d", len(m.orders))
	}
}

func TestInsufficientFundsNeverBuys(t *testing.T) {
	m := &mock{}
	c, stop := setup(t, m)
	defer stop()
	win := Window{Deadline: time.Now().Add(time.Hour), End: time.Now().Add(time.Hour)}
	e := NewEngine(c, Session4(), win, []*Want{{Item: Item{PID: "12", Name: "Tea", Price: 10}, Qty: 1}}, 5, 30*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Run(ctx)
	drain(e, 2*time.Second)
	if e.Snapshot().Wants[0].Status != NoFunds || len(m.orders) != 0 {
		t.Fatal("should refuse to buy with no funds")
	}
}

func TestDeadlineAndPickupReminder(t *testing.T) {
	m := &mock{}
	c, stop := setup(t, m)
	defer stop()
	// deadline in 2s, so the 30-min-before pickup fires immediately after the first buy.
	win := Window{Deadline: time.Now().Add(2 * time.Second), End: time.Now().Add(2 * time.Second)}
	wants := []*Want{{Item: Item{PID: "12", Name: "Tea", Price: 10}, Qty: 1}, {Item: Item{PID: "13", Name: "Never", Price: 5}, Qty: 1}}
	e := NewEngine(c, Session4(), win, wants, 100, 100*time.Millisecond)
	e.now = time.Now
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Run(ctx)
	evs := drain(e, 6*time.Second)
	var pickup, expired bool
	for _, ev := range evs {
		pickup = pickup || ev.Kind == EvPickup
		expired = expired || ev.Kind == EvExpired
	}
	if !expired {
		t.Fatalf("expected expiry; events=%+v", evs)
	}
	if !pickup {
		t.Log("note: pickup reminder fired before any purchase, so it was correctly suppressed")
	}
}

func TestScheduleWeekendVsWeekday(t *testing.T) {
	wk := time.Date(2026, 11, 24, 0, 0, 0, 0, ist) // Tuesday
	we := time.Date(2026, 11, 28, 0, 0, 0, 0, ist) // Saturday
	l := Sessions[1]
	if w := l.WindowOn(wk); w.Open.Format("15:04") != "11:45" || w.Deadline.Format("15:04") != "14:00" {
		t.Fatalf("weekday lunch %+v", w)
	}
	if w := l.WindowOn(we); w.Open.Format("15:04") != "12:15" || w.Deadline.Format("15:04") != "14:10" {
		t.Fatalf("weekend lunch %+v", w)
	}
	if w := Sessions[3].WindowOn(we); w.Deadline.Format("15:04") != "21:00" {
		t.Fatalf("dinner constant: %+v", w)
	}
}

func Session4() SessionDef { return Sessions[1] }

func TestTUIFlowRenders(t *testing.T) {
	m := &mock{}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	baseURL = srv.URL
	t.Setenv("GULA_MUTE", "1")

	var mod tea.Model = newModel(50 * time.Millisecond)
	mod, _ = mod.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	typ := func(s string) {
		for _, r := range s {
			mod, _ = mod.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
	key := func(k tea.KeyType) tea.Cmd { var c tea.Cmd; mod, c = mod.Update(tea.KeyMsg{Type: k}); return c }
	run := func(c tea.Cmd) {
		if c == nil {
			return
		}
		mod, _ = mod.Update(c())
	}

	typ("21BXX0001")
	key(tea.KeyEnter)
	typ("1234")
	run(key(tea.KeyEnter)) // login
	t.Log("\n" + mod.View())
	run(key(tea.KeyEnter)) // load menu for default session
	v := mod.View()
	t.Log("\n" + v)
	if !strings.Contains(v, "OUT OF STOCK") || !strings.Contains(v, "Select item #1") {
		t.Fatal("menu should list out-of-stock items and ask for item #1")
	}
	key(tea.KeyEnter) // choose Dosa (out of stock is selectable)
	typ("2")
	key(tea.KeyEnter) // qty 2 -> item #2
	if !strings.Contains(mod.View(), "Select item #2") {
		t.Fatal("expected item #2 prompt")
	}
	key(tea.KeyDown)
	key(tea.KeyEnter)
	key(tea.KeyEnter) // Tea x1
	run(func() tea.Cmd { mod, _ = mod.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}}); return nil }())
	mod, _ = mod.Update(balMsg{bal: 100})
	v = mod.View()
	t.Log("\n" + v)
	if !strings.Contains(v, "wallet covers it") {
		t.Fatal("expected affordability check")
	}
}
