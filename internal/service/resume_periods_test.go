package service

import (
	"strings"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/models"
)

var dec2026 = time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)

func TestParsePeriod_ResumeFormats(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		months   int
	}{
		{"September 2022 - Present", "Sep 2022 – present", 52},
		{"Since October 2024", "Oct 2024 – present", 27},
		{"September 2023 till October 2024", "Sep 2023 – Oct 2024", 14},
		{"Jun 2022 till September 2023", "Jun 2022 – Sep 2023", 16},
		{"March 2022 - Aug 2022", "Mar 2022 – Aug 2022", 6},
		{"03/2022 – 08/2022", "Mar 2022 – Aug 2022", 6},
		{"2019 - 2021", "Jan 2019 – Dec 2021", 36},
		{"Sept. 2020 to Current", "Sep 2020 – present", 76},
	} {
		p, ok := parsePeriod(tc.in, dec2026)
		if !ok || p.String() != tc.want || p.months() != tc.months {
			t.Errorf("%q: got %q, %d months (ok=%v); want %q, %d", tc.in, p.String(), p.months(), ok, tc.want, tc.months)
		}
	}
	for _, bad := range []string{"", "Two years", "2022", "Aug 2024 - Jan 2023"} {
		if _, ok := parsePeriod(bad, dec2026); ok {
			t.Errorf("%q must not parse", bad)
		}
	}
}

func TestFormatMonthsAndTotal(t *testing.T) {
	if got := formatMonths(52); got != "4 yrs 4 mos" {
		t.Fatal(got)
	}
	if formatMonths(12) != "1 yr" || formatMonths(1) != "1 mo" || formatMonths(14) != "1 yr 2 mos" {
		t.Fatal("unit wording")
	}
	a, _ := parsePeriod("Jan 2020 - Dec 2020", dec2026)
	b, _ := parsePeriod("Jun 2020 - Jun 2021", dec2026) // overlaps a by 7 months
	c, _ := parsePeriod("Jan 2023 - Dec 2023", dec2026)
	if got := totalMonths([]period{a, b, c}); got != 18+12 {
		t.Fatalf("overlaps must count once: got %d", got)
	}
}

func TestCompanyKeys_MatchesSpellingVariants(t *testing.T) {
	ck := candidateRole{keys: companyKeys("Northwind Cloud India Private Limited")}
	ck2 := candidateRole{keys: companyKeys("Northwind Cloud (Previously Blue Harbor)")}
	ttn := candidateRole{keys: companyKeys("Blue Harbor Pvt. Ltd.")}
	cmg := candidateRole{keys: companyKeys("Contoso Media Group(CMG)")}
	if !sameCompany(ck, ck2) || !sameCompany(ck2, ttn) {
		t.Fatalf("variants must match: %v %v %v", ck.keys, ck2.keys, ttn.keys)
	}
	if sameCompany(ck, cmg) || !sameCompany(cmg, candidateRole{keys: companyKeys("CMG")}) {
		t.Fatalf("cmg keys %v", cmg.keys)
	}
}

// The reported case: Priya was at Northwind Cloud Sep 2023 – Oct 2024 while
// Alex has been there since Sep 2022.
func TestSharedEmployment_ReportedCase(t *testing.T) {
	alex := &models.ResumeProfile{CandidateName: "Alex Kim", Experience: `[
		{"role":"Software Engineer","company":"Northwind Cloud","duration":"September 2022 - Present"},
		{"role":"Software Engineer Intern","company":"Tailspin Labs","duration":"March 2022 - August 2022"}]`}
	priya := &models.ResumeProfile{CandidateName: "Priya Nair", Experience: `[
		{"role":"Staff Engineer","company":"Contoso Media Group(CMG)","duration":"Since October 2024"},
		{"role":"Technical Lead(Manager)","company":"Northwind Cloud India Private Limited","duration":"September 2023 till October 2024"},
		{"role":"Principal Engineer","company":"Fabrikam Systems(FSY)","duration":"Jun 2022 till September 2023"}]`}

	block := sharedEmploymentBlock([]namedRoles{
		{name: "Alex Kim", roles: profileRoles(alex, dec2026)},
		{name: "Priya Nair", roles: profileRoles(priya, dec2026)},
	})
	want := "Alex Kim and Priya Nair were both at Northwind Cloud from Sep 2023 – Oct 2024 (1 yr 2 mos)"
	if !strings.Contains(block, want) {
		t.Fatalf("want %q in:\n%s", want, block)
	}

	prof := formatResumeProfile(alex, dec2026)
	for _, want := range []string{
		"Software Engineer at Northwind Cloud (September 2022 - Present) [Sep 2022 – present, 4 yrs 4 mos]",
		"Total experience: 4 yrs 10 mos (as of Dec 2026",
	} {
		if !strings.Contains(prof, want) {
			t.Fatalf("profile missing %q:\n%s", want, prof)
		}
	}
}

func TestSharedEmployment_SaysNoneAndNeedsTwo(t *testing.T) {
	a := namedRoles{name: "A", roles: candidateRoles([]profileRole{{Company: "Acme", Duration: "2019 - 2020"}}, dec2026)}
	b := namedRoles{name: "B", roles: candidateRoles([]profileRole{{Company: "Acme Inc", Duration: "2021 - 2022"}}, dec2026)}
	if got := sharedEmploymentBlock([]namedRoles{a, b}); !strings.Contains(got, "A and B: no employer in common during the same months") {
		t.Fatalf("same employer at different times is not shared:\n%s", got)
	}
	if sharedEmploymentBlock([]namedRoles{a}) != "" {
		t.Fatal("one candidate: no block")
	}
}
