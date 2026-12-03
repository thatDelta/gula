package main

import "time"

// Session timings (IST). Weekend = Sat/Sun; breakfast & lunch run 30 min later on weekends.
// Staff usually start entering items ~15 min before start, so ordering "opens" at start-openLead.
// To stay safe on pickup, weekend sniping stops weekendEndTrim before the nominal end.
const (
	openLead       = 15 * time.Minute
	weekendEndTrim = 20 * time.Minute
	pickupWarn     = 30 * time.Minute
)

type SessionDef struct {
	ID    string
	Name  string
	Start [2]int // h, m weekday
	End   [2]int
	// WeekendShift: weekends start & end this much later.
	WeekendShift time.Duration
}

var Sessions = []SessionDef{
	{"1", "Breakfast", [2]int{7, 0}, [2]int{9, 0}, 30 * time.Minute},
	{"2", "Lunch", [2]int{12, 0}, [2]int{14, 0}, 30 * time.Minute},
	{"3", "Snacks", [2]int{17, 0}, [2]int{18, 30}, 0},
	{"4", "Dinner", [2]int{19, 0}, [2]int{21, 0}, 0},
}

func isWeekend(t time.Time) bool {
	d := t.In(ist).Weekday()
	return d == time.Saturday || d == time.Sunday
}

type Window struct {
	Open     time.Time // staff start entering items
	Deadline time.Time // stop sniping (last sensible moment to place an order)
	End      time.Time // nominal session end
}

func (s SessionDef) WindowOn(day time.Time) Window {
	d := day.In(ist)
	at := func(hm [2]int) time.Time {
		return time.Date(d.Year(), d.Month(), d.Day(), hm[0], hm[1], 0, 0, ist)
	}
	start, end := at(s.Start), at(s.End)
	deadline := end
	if isWeekend(d) {
		start, end = start.Add(s.WeekendShift), end.Add(s.WeekendShift)
		deadline = end
		if s.WeekendShift > 0 {
			deadline = end.Add(-weekendEndTrim)
		}
	}
	return Window{Open: start.Add(-openLead), Deadline: deadline, End: end}
}

// DefaultSession picks the session that is running now, otherwise the next one today
// (falling back to the last session if all are over).
func DefaultSession(now time.Time) SessionDef {
	for _, s := range Sessions {
		if now.Before(s.WindowOn(now).Deadline) {
			return s
		}
	}
	return Sessions[len(Sessions)-1]
}
