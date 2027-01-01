package graph

import (
	"testing"
	"time"
)

func TestPeriod_Days(t *testing.T) {
	day := func(d *time.Time) string {
		if d == nil {
			return ""
		}
		return d.Format(time.DateOnly)
	}
	for _, tc := range []struct{ start, end, from, to string }{
		{"2020-01", "2023-06", "2020-01-01", "2023-06-30"},
		{"2019", "2021", "2019-01-01", "2021-12-31"},
		{"2024-02", "2024-02", "2024-02-01", "2024-02-29"},
		{"2024-10", "Present", "2024-10-01", ""},
		{"2025-03", "", "2025-03-01", ""}, // one date: a deal, a certificate
		{"", "2016", "", "2016-12-31"},
		{"2025-03-14", "", "2025-03-14", ""},
	} {
		p := newPeriod(tc.start, tc.end)
		from, to := p.Days()
		if !p.valid() || day(from) != tc.from || day(to) != tc.to {
			t.Errorf("%+v: %s to %s, valid %v", p, day(from), day(to), p.valid())
		}
	}
	for _, p := range []Period{{"2024-08", "2023-01"}, {"Jan 2020", ""}, {"2020-13", ""}, {"2020", "now"}} {
		if p.valid() {
			t.Errorf("%+v must not be valid", p)
		}
	}
	if !(Period{"2020", "2021-12"}).same(Period{"2020-01", "2021"}) || (Period{"2020", ""}).same(Period{"2020", present}) {
		t.Error("periods are compared by day, and an open end is not an unknown one")
	}
}
