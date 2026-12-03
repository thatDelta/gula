package main

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"time"
)

type WantStatus int

const (
	Hunting WantStatus = iota
	Done
	NoFunds
	Halted // payment uncertain: needs a manual look at order history
)

func (s WantStatus) String() string {
	return [...]string{"hunting", "BAGGED", "no funds", "CHECK ORDERS"}[s]
}

type Want struct {
	Item   Item
	Qty    int // total wanted
	Bought int
	Status WantStatus
	Orders []string
}

func (w *Want) Remaining() int { return w.Qty - w.Bought }

type EventKind int

const (
	EvInfo EventKind = iota
	EvWarn
	EvBought // an item was purchased: notify!
	EvPickup // 30 min before session end
	EvFinished
	EvExpired
)

type Event struct {
	Kind  EventKind
	Msg   string
	Title string
	At    time.Time
}

type Snapshot struct {
	Wants      []Want
	Balance    float64
	Polls      int
	Errors     int
	LastPoll   time.Time
	LastLat    time.Duration
	NextPoll   time.Time
	Interval   time.Duration
	Deadline   time.Time
	MenuOpen   bool // menu returned any items on the last poll
	MenuItems  int
	LastErr    string
	TotalSpent float64
}

type Engine struct {
	c        *Client
	sess     SessionDef
	win      Window
	base     time.Duration
	now      func() time.Time
	Events   chan Event
	mu       sync.Mutex
	snap     Snapshot
	wants    []*Want
	pickedUp bool
}

func NewEngine(c *Client, sess SessionDef, win Window, wants []*Want, balance float64, base time.Duration) *Engine {
	e := &Engine{c: c, sess: sess, win: win, base: base, now: nowIST, wants: wants,
		Events: make(chan Event, 64)}
	e.snap.Balance = balance
	e.snap.Interval = base
	e.snap.Deadline = win.Deadline
	return e
}

func (e *Engine) Snapshot() Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.snap
	s.Wants = make([]Want, len(e.wants))
	for i, w := range e.wants {
		s.Wants[i] = *w
	}
	return s
}

func (e *Engine) emit(k EventKind, title, msg string) {
	ev := Event{Kind: k, Title: title, Msg: msg, At: e.now()}
	select {
	case e.Events <- ev:
	default: // UI is behind; drop rather than block the sniper
	}
}

func (e *Engine) allDone() bool {
	for _, w := range e.wants {
		if w.Status == Hunting {
			return false
		}
	}
	return true
}

func (e *Engine) boughtSummary() string {
	out := ""
	for _, w := range e.wants {
		if w.Bought > 0 {
			if out != "" {
				out += ", "
			}
			out += fmt.Sprintf("%dx %s", w.Bought, w.Item.Name)
		}
	}
	return out
}

// Run polls the menu until everything is bought, the session deadline passes, or ctx is cancelled.
func (e *Engine) Run(ctx context.Context) {
	failStreak := 0
	for {
		if e.allDone() {
			e.emit(EvFinished, "All done", "Nothing left to hunt. Go eat.")
			return
		}
		now := e.now()
		if !e.pickedUp && !now.Before(e.win.Deadline.Add(-pickupWarn)) {
			if s := e.boughtSummary(); s != "" {
				e.pickedUp = true
				e.emit(EvPickup, "Go pick up your order", fmt.Sprintf("%s — session closes %s", s, e.win.End.Format("15:04")))
			}
		}
		if !now.Before(e.win.Deadline) {
			e.emit(EvExpired, "Session over", "Deadline reached; sniping stopped. "+e.boughtSummary())
			return
		}

		lat, err := e.poll(ctx)
		if ctx.Err() != nil {
			return
		}
		next := e.base
		if err != nil {
			failStreak++
			// Exponential backoff with a cap: be gentle on a struggling server.
			next = e.base << min(failStreak, 3)
			if next > 60*time.Second {
				next = 60 * time.Second
			}
		} else {
			failStreak = 0
			// Slow server => poll less often (keep our cost to ~25% duty cycle).
			if lat*4 > next {
				next = lat * 4
			}
		}
		// ±15% jitter so we never hammer on a fixed beat.
		next = time.Duration(float64(next) * (0.85 + 0.3*rand.Float64()))
		// Wake exactly at the pickup / deadline moments.
		for _, t := range []time.Time{e.win.Deadline.Add(-pickupWarn), e.win.Deadline} {
			if d := t.Sub(e.now()); d > 0 && d < next && !(t.Equal(e.win.Deadline.Add(-pickupWarn)) && e.pickedUp) {
				next = d + 50*time.Millisecond
			}
		}
		e.mu.Lock()
		e.snap.Interval = next
		e.snap.NextPoll = e.now().Add(next)
		e.mu.Unlock()

		select {
		case <-time.After(next):
		case <-ctx.Done():
			return
		}
	}
}

func (e *Engine) poll(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	items, err := e.c.Menu(ctx, e.sess.ID, e.now())
	lat := time.Since(start)

	e.mu.Lock()
	e.snap.Polls++
	e.snap.LastPoll = e.now()
	e.snap.LastLat = lat
	if err != nil {
		e.snap.Errors++
		e.snap.LastErr = err.Error()
		e.mu.Unlock()
		return lat, err
	}
	e.snap.LastErr = ""
	e.snap.MenuItems = len(items)
	e.snap.MenuOpen = len(items) > 0
	e.mu.Unlock()

	byPID := make(map[string]Item, len(items))
	for _, it := range items {
		byPID[it.PID] = it
	}
	for _, w := range e.wants {
		if w.Status != Hunting {
			continue
		}
		it, ok := byPID[w.Item.PID]
		if !ok || !it.InStock() {
			continue
		}
		e.attempt(ctx, w, it)
		if ctx.Err() != nil {
			return lat, nil
		}
	}
	return lat, nil
}

// attempt buys as many units of w as are in stock and affordable.
func (e *Engine) attempt(ctx context.Context, w *Want, it Item) {
	qty := w.Remaining()
	if it.Limited() && int(it.Stock) < qty {
		qty = int(it.Stock)
	}
	e.mu.Lock()
	bal := e.snap.Balance
	e.mu.Unlock()
	if it.Price > 0 {
		if afford := int(bal / it.Price); afford < qty {
			qty = afford
		}
	}
	if qty <= 0 {
		e.mu.Lock()
		w.Status = NoFunds
		e.mu.Unlock()
		e.emit(EvWarn, "Out of funds", fmt.Sprintf("%s is in stock but wallet ₹%.0f can't cover ₹%.0f", it.Name, bal, it.Price))
		return
	}
	e.emit(EvInfo, "", fmt.Sprintf("⚡ %s IN STOCK — firing %dx", it.Name, qty))
	line := Line{Item: it, Qty: qty}
	orderNo, err := e.c.Buy(ctx, line, e.now())
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if pe, ok := err.(*PurchaseError); ok && pe.Uncertain {
			e.mu.Lock()
			w.Status = Halted
			w.Orders = append(w.Orders, orderNo)
			e.mu.Unlock()
			e.emit(EvWarn, "CHECK YOUR ORDERS", fmt.Sprintf("%s: %v. Order %s may have gone through — check history before retrying.", it.Name, err, orderNo))
			return
		}
		e.emit(EvWarn, "", fmt.Sprintf("miss on %s: %v (will retry)", it.Name, err))
		return
	}
	e.mu.Lock()
	w.Bought += qty
	w.Orders = append(w.Orders, orderNo)
	if w.Remaining() <= 0 {
		w.Status = Done
	}
	e.snap.Balance -= it.Price * float64(qty)
	e.snap.TotalSpent += it.Price * float64(qty)
	e.mu.Unlock()
	// Resync the real balance in the background of the next poll tick; failure is harmless.
	if b, berr := e.c.Balance(ctx); berr == nil {
		e.mu.Lock()
		e.snap.Balance = b
		e.mu.Unlock()
	}
	e.emit(EvBought, "Got it: "+it.Name, fmt.Sprintf("%dx %s bought (order %s, ₹%.0f). Pick-up is open — you can bail anytime.", qty, it.Name, orderNo, it.Price*float64(qty)))
}
