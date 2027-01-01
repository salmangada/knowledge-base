package graph

import (
	"strings"
	"time"
)

// Period is when a connection held, as the model read it from the dates in
// the text: "2020", "2020-03" or "2020-03-15", and "" where the text does not
// say. End is "present" when it still goes on.
type Period struct {
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
}

const present = "present"

func newPeriod(start, end string) Period {
	return Period{Start: strings.TrimSpace(start), End: strings.ToLower(strings.TrimSpace(end))}
}

func (p Period) Ongoing() bool { return p.End == present }

// Days returns the first and the last day, nil where there is none.
func (p Period) Days() (from, to *time.Time) {
	if first, _, ok := daysOf(p.Start); ok {
		from = &first
	}
	if _, last, ok := daysOf(p.End); ok {
		to = &last
	}
	return from, to
}

// valid reports whether both sides can be read and are in order.
func (p Period) valid() bool {
	from, to := p.Days()
	return (from != nil) == (p.Start != "") && (to != nil || p.End == "" || p.Ongoing()) &&
		(from == nil || to == nil || !to.Before(*from))
}

// same compares by day, so "2020" and "2020-01" start together.
func (p Period) same(q Period) bool {
	equal := func(a, b *time.Time) bool { return (a == nil) == (b == nil) && (a == nil || a.Equal(*b)) }
	pf, pt := p.Days()
	qf, qt := q.Days()
	return p.Ongoing() == q.Ongoing() && equal(pf, qf) && equal(pt, qt)
}

// daysOf returns the first and last day of a year, a month or a day.
func daysOf(s string) (first, last time.Time, ok bool) {
	for _, f := range []struct {
		layout              string
		years, months, days int
	}{{"2006", 1, 0, 0}, {"2006-01", 0, 1, 0}, {time.DateOnly, 0, 0, 1}} {
		if first, err := time.Parse(f.layout, s); err == nil {
			return first, first.AddDate(f.years, f.months, f.days).AddDate(0, 0, -1), true
		}
	}
	return first, last, false
}
