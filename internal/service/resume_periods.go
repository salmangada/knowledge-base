package service

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Employment dates are worked out in code, not left to the chat model:
// models often get "does Sep 2023 – Oct 2024 fall inside Sep 2022 – Present?"
// wrong, and treat "Northwind Cloud India Private Limited" and "Northwind Cloud" as
// different companies. The profile block carries the computed periods,
// lengths, totals and shared employers so the model only has to read them.

// monthIndex is a calendar month as year*12 + (month-1), so subtraction
// gives a number of months.
type monthIndex int

func monthOf(t time.Time) monthIndex { return monthIndex(t.Year()*12 + int(t.Month()) - 1) }

func (m monthIndex) String() string {
	return time.Month(int(m)%12 + 1).String()[:3] + " " + strconv.Itoa(int(m)/12)
}

// period is a closed range of months; both ends count (Sep 2023 – Oct 2024
// is 14 months, as LinkedIn counts it).
type period struct {
	start, end monthIndex
	current    bool // ends "Present"
}

func (p period) months() int { return int(p.end-p.start) + 1 }

func (p period) String() string {
	end := p.end.String()
	if p.current {
		end = "present"
	}
	return p.start.String() + " – " + end
}

var (
	monthNames = map[string]int{
		"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
		"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
	}
	// A date: "September 2022", "Sept. 2022", "Sep'22"? (not supported), "09/2022", "2022-09", "2022".
	dateRe    = regexp.MustCompile(`(?i)\b(?:(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?,?\s*)?((?:19|20)\d{2})\b|\b(\d{1,2})[/.](\d{4})\b|\b((?:19|20)\d{2})-(\d{1,2})\b`)
	presentRe = regexp.MustCompile(`(?i)\b(present|current(ly)?|now|today|ongoing|till date|to date)\b`)
	sinceRe   = regexp.MustCompile(`(?i)^\s*(since|from|starting)\b`)
)

type parsedDate struct {
	m        monthIndex
	yearOnly bool
}

// parsePeriod reads a resume duration such as "September 2022 - Present",
// "Since October 2024", "Jun 2022 till September 2023", "03/2022 – 08/2022"
// or "2019 - 2021". Year-only starts count from January and year-only ends
// through December. Ends after now are cut to now. ok is false when the text
// has no usable start or the range runs backwards.
func parsePeriod(text string, now time.Time) (period, bool) {
	var dates []parsedDate
	for _, m := range dateRe.FindAllStringSubmatch(text, -1) {
		switch {
		case m[2] != "":
			y, _ := strconv.Atoi(m[2])
			if m[1] == "" {
				dates = append(dates, parsedDate{monthIndex(y * 12), true})
			} else {
				dates = append(dates, parsedDate{monthIndex(y*12 + monthNames[strings.ToLower(m[1][:3])] - 1), false})
			}
		case m[4] != "":
			mo, _ := strconv.Atoi(m[3])
			y, _ := strconv.Atoi(m[4])
			if mo >= 1 && mo <= 12 {
				dates = append(dates, parsedDate{monthIndex(y*12 + mo - 1), false})
			}
		case m[5] != "":
			y, _ := strconv.Atoi(m[5])
			mo, _ := strconv.Atoi(m[6])
			if mo >= 1 && mo <= 12 {
				dates = append(dates, parsedDate{monthIndex(y*12 + mo - 1), false})
			}
		}
	}
	if len(dates) == 0 {
		return period{}, false
	}
	nowM := monthOf(now)
	p := period{start: dates[0].m}
	switch {
	case len(dates) >= 2:
		p.end = dates[1].m
		if dates[1].yearOnly {
			p.end += 11
		}
	case presentRe.MatchString(text) || sinceRe.MatchString(text):
		p.end, p.current = nowM, true
	default:
		return period{}, false // one date and no "Present": length unknown
	}
	if presentRe.MatchString(text) && len(dates) == 1 {
		p.current = true
	}
	if p.end > nowM {
		p.end = nowM
	}
	if p.start > p.end {
		return period{}, false
	}
	return p, true
}

// formatMonths renders a length as "4 yrs 4 mos", "1 yr", "11 mos".
func formatMonths(n int) string {
	if n <= 0 {
		return "0 mos"
	}
	y, m := n/12, n%12
	part := func(v int, one, many string) string {
		if v == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", v, many)
	}
	switch {
	case y == 0:
		return part(m, "mo", "mos")
	case m == 0:
		return part(y, "yr", "yrs")
	default:
		return part(y, "yr", "yrs") + " " + part(m, "mo", "mos")
	}
}

// totalMonths counts the months covered by any of the periods, so
// overlapping roles are not counted twice.
func totalMonths(ps []period) int {
	if len(ps) == 0 {
		return 0
	}
	sorted := append([]period(nil), ps...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].start < sorted[j].start })
	total := 0
	cur := sorted[0]
	for _, p := range sorted[1:] {
		if p.start <= cur.end+1 {
			if p.end > cur.end {
				cur.end = p.end
			}
			continue
		}
		total += cur.months()
		cur = p
	}
	return total + cur.months()
}

var companyNoise = map[string]bool{
	"private": true, "pvt": true, "limited": true, "ltd": true, "llc": true, "llp": true,
	"inc": true, "incorporated": true, "corp": true, "corporation": true, "plc": true,
	"gmbh": true, "co": true, "company": true, "the": true,
	"india": true, "usa": true, "us": true, "uk": true,
}

var (
	parenRe    = regexp.MustCompile(`\(([^)]*)\)`)
	formerlyRe = regexp.MustCompile(`(?i)^\s*(previously|formerly|earlier|now|was|acquired by)\s+`)
)

// companyKeys returns the normalized names a company is known by: its name
// without legal suffixes, country words, case and punctuation, plus any
// former name or acronym given in brackets ("Northwind Cloud (Previously
// Blue Harbor)" → northwind cloud, blue harbor; "Contoso Media Group(CMG)" →
// contoso media group, cmg).
func companyKeys(name string) []string {
	var keys []string
	add := func(s string) {
		if k := normalizeCompany(s); k != "" {
			for _, have := range keys {
				if have == k {
					return
				}
			}
			keys = append(keys, k)
		}
	}
	for _, m := range parenRe.FindAllStringSubmatch(name, -1) {
		inner := strings.TrimSpace(m[1])
		if formerlyRe.MatchString(inner) {
			add(formerlyRe.ReplaceAllString(inner, ""))
		} else if len(inner) <= 6 && !strings.ContainsRune(inner, ' ') {
			add(inner) // an acronym such as CMG
		}
	}
	add(parenRe.ReplaceAllString(name, " "))
	// keys[0] should be the main name; it was added last.
	if n := len(keys); n > 1 {
		keys[0], keys[n-1] = keys[n-1], keys[0]
	}
	return keys
}

func normalizeCompany(s string) string {
	s = strings.ToLower(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return ' '
	}, s)
	var kept []string
	for _, w := range strings.Fields(s) {
		if !companyNoise[w] {
			kept = append(kept, w)
		}
	}
	return strings.Join(kept, " ")
}

// candidateRole is one role of a profile with its parsed period.
type candidateRole struct {
	company string
	keys    []string
	period  period
}

// candidateRoles parses a profile's roles; roles whose dates do not parse
// are left out.
func candidateRoles(roles []profileRole, now time.Time) []candidateRole {
	var out []candidateRole
	for _, r := range roles {
		p, ok := parsePeriod(r.Duration, now)
		keys := companyKeys(r.Company)
		if !ok || len(keys) == 0 {
			continue
		}
		out = append(out, candidateRole{company: strings.TrimSpace(r.Company), keys: keys, period: p})
	}
	return out
}

func sameCompany(a, b candidateRole) bool {
	for _, ka := range a.keys {
		for _, kb := range b.keys {
			if ka == kb {
				return true
			}
		}
	}
	return false
}

// namedRoles is one candidate's parsed roles.
type namedRoles struct {
	name  string
	roles []candidateRole
}

// sharedEmploymentBlock lists, for every pair of candidates, the employers
// they were at during the same months, with the overlapping range. It says
// so explicitly when there is none, and returns "" for fewer than two
// candidates.
func sharedEmploymentBlock(cands []namedRoles) string {
	if len(cands) < 2 {
		return ""
	}
	var lines []string
	seen := map[string]bool{}
	for i := 0; i < len(cands); i++ {
		for j := i + 1; j < len(cands); j++ {
			a, b := cands[i], cands[j]
			found := false
			for _, ra := range a.roles {
				for _, rb := range b.roles {
					if !sameCompany(ra, rb) {
						continue
					}
					start, end := ra.period.start, ra.period.end
					if rb.period.start > start {
						start = rb.period.start
					}
					if rb.period.end < end {
						end = rb.period.end
					}
					if start > end {
						continue
					}
					ov := period{start: start, end: end, current: ra.period.current && rb.period.current && end == ra.period.end}
					line := fmt.Sprintf("- %s and %s were both at %s from %s (%s). %s: %s; %s: %s.",
						a.name, b.name, ra.company, ov, formatMonths(ov.months()),
						a.name, ra.period, b.name, rb.period)
					if !seen[line] {
						seen[line] = true
						lines = append(lines, line)
					}
					found = true
				}
			}
			if !found {
				lines = append(lines, fmt.Sprintf("- %s and %s: no employer in common during the same months (matched by company name).", a.name, b.name))
			}
		}
	}
	return "## Shared employment (computed from the resumes' dates)\n" + strings.Join(lines, "\n") + "\n"
}
