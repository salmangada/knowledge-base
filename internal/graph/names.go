package graph

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Names are the cleaned forms of one written name. Two names are the same
// when they share one of Names; the other two are only hints.
type Names struct {
	Names    []string // the main form first, then former and usual names
	Acronyms []string
	Bare     string // without a text in brackets that may tell two apart
}

func (n Names) hints() []string {
	if n.Bare == "" {
		return n.Acronyms
	}
	return append(slices.Clone(n.Acronyms), n.Bare)
}

// NameForms cleans a name for matching within its kind.
func NameForms(kind Kind, name string) Names {
	if kind != KindOrganization {
		return Names{Names: nonEmpty(nameKey(kind, name))}
	}
	var f Names
	var former []string
	main := bracketRe.ReplaceAllStringFunc(name, func(s string) string {
		inner := strings.TrimSpace(strings.Trim(s, "()"))
		switch {
		case formerRe.MatchString(inner):
			former = append(former, nameKey(kind, formerRe.ReplaceAllString(inner, "")))
		case isAcronym(inner):
			f.Acronyms = append(f.Acronyms, strings.ToLower(inner))
		default: // "(Delhi)": part of the name
			return s
		}
		return " "
	})
	f.Names = nonEmpty(append([]string{nameKey(kind, main)}, former...)...)
	if bare := bracketRe.ReplaceAllString(main, " "); bare != main {
		f.Bare = nameKey(kind, bare)
	}
	return f
}

// nonEmpty drops empty and repeated names.
func nonEmpty(names ...string) []string {
	var out []string
	for _, n := range names {
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// nameForms also gives the usual name when the type's aliases know the name.
func (t EntityType) nameForms(name string) Names {
	f := NameForms(t.Kind, name)
	for _, usual := range sortedKeys(t.Aliases) {
		if slices.ContainsFunc(t.Aliases[usual], func(other string) bool { return slices.Contains(f.Names, nameKey(t.Kind, other)) }) {
			f.Names = nonEmpty(append(f.Names, nameKey(t.Kind, usual))...)
		}
	}
	return f
}

var (
	bracketRe = regexp.MustCompile(`\(([^)]*)\)`)
	formerRe  = regexp.MustCompile(`(?i)^\s*(previously known as|formerly known as|previously|formerly|earlier|now|was)\s+`)
)

func isAcronym(s string) bool {
	if len(s) < 2 || len(s) > 8 {
		return false
	}
	for _, r := range s {
		if !unicode.IsUpper(r) && !unicode.IsDigit(r) && r != '&' {
			return false
		}
	}
	return true
}

// nameKey is the cleaned form of a name without brackets.
func nameKey(kind Kind, name string) string {
	switch kind {
	case KindOrganization:
		return organizationKey(name)
	case KindTopic:
		return topicKey(name)
	case KindPerson:
		return personKey(name)
	}
	return strings.Join(words(strings.ReplaceAll(name, "+", " plus ")), " ") // Disney+ is not Disney
}

// foldText lowers the text and removes accents.
func foldText(s string) string {
	s = norm.NFD.String(strings.ToLower(s))
	return norm.NFC.String(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) && r < 0x0400 { // accents of Latin and Greek letters
			return -1
		}
		return r
	}, s))
}

// words splits text into lower-case words of letters and digits. Apostrophes
// and dots inside a word join it: L'Oréal, S.A., Node.js.
func words(s string) []string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsMark(r):
			return r
		case r == '.', r == '\'', r == '’':
			return -1
		}
		return ' '
	}, foldText(s))
	return strings.Fields(s)
}

var (
	legalWords = wordSet("private pvt limited ltd llc llp inc incorporated corp corporation plc gmbh ag sa srl bv nv pty co company")
	titleWords = wordSet("mr mrs ms miss dr prof professor phd md mba jr sr")
)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// organizationKey drops a leading "the" and legal words at the end, so
// "The Acme Company Ltd" is "acme".
func organizationKey(name string) string {
	w := words(name)
	if len(w) > 1 && w[0] == "the" {
		w = w[1:]
	}
	end := len(w)
	for end > 1 && legalWords[w[end-1]] {
		end--
	}
	return strings.Join(w[:end], " ")
}

// topicKey joins the words and keeps + and #, so C, C++ and C# differ and
// "Spring Boot" equals "SpringBoot".
func topicKey(name string) string {
	s := strings.TrimSpace(foldText(name))
	if strings.HasPrefix(s, ".") && len(s) > 1 {
		s = "dot" + s[1:]
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '+' || r == '#' {
			return r
		}
		return -1
	}, s)
}

func personKey(name string) string {
	all := words(name)
	w := slices.DeleteFunc(slices.Clone(all), func(s string) bool { return titleWords[s] })
	if len(w) == 0 {
		w = all
	}
	return strings.Join(w, " ")
}

// compatiblePersonNames reports whether two names could be one person's: the
// first and the last names agree, or one is the other's initial or left out.
func compatiblePersonNames(a, b string) bool {
	wa, wb := strings.Fields(personKey(a)), strings.Fields(personKey(b))
	if len(wa) == 0 || len(wb) == 0 {
		return false
	}
	agree := func(x, y string) bool {
		return x == y || (len([]rune(x)) == 1 || len([]rune(y)) == 1) && (strings.HasPrefix(x, y) || strings.HasPrefix(y, x))
	}
	return agree(wa[0], wb[0]) && (len(wa) == 1 || len(wb) == 1 || agree(wa[len(wa)-1], wb[len(wb)-1]))
}

// fullPersonName reports whether a name has two words that are not initials.
func fullPersonName(name string) bool {
	n := 0
	for _, w := range strings.Fields(personKey(name)) {
		if len([]rune(w)) > 1 {
			n++
		}
	}
	return n >= 2
}

var (
	emailRe  = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,}`)
	domainRe = regexp.MustCompile(`^(?:https?://)?(?:www\.)?([a-z0-9\-]+(?:\.[a-z0-9\-]+)*\.[a-z]{2,})(?:[/?#:].*)?$`)
	doiRe    = regexp.MustCompile(`10\.\d{4,9}/[^\s"<>]+`)
)

// sharedSites host pages or mail of many organizations, so they identify none.
var sharedSites = wordSet("gmail.com googlemail.com outlook.com hotmail.com live.com yahoo.com yahoo.co.in icloud.com proton.me protonmail.com aol.com gmx.de rediffmail.com qq.com 163.com linkedin.com github.com gitlab.com facebook.com twitter.com x.com youtube.com medium.com instagram.com wikipedia.org en.wikipedia.org google.com sites.google.com")

// KeyValue cleans a value that identifies an entity for certain; "" when the
// text is not such a value.
func KeyValue(keyType, raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch keyType {
	case "email":
		return emailRe.FindString(s)
	case "phone":
		digits := digitsOf(s)
		if len(digits) < 8 || len(digits) > 15 || isDate(s) {
			return ""
		}
		// Country code and leading zero are written or left out at will.
		if len(digits) > 10 {
			digits = digits[len(digits)-10:]
		}
		return digits
	case "domain":
		if m := domainRe.FindStringSubmatch(s); m != nil && !sharedSites[m[1]] {
			return m[1]
		}
	case "doi":
		return strings.TrimRight(doiRe.FindString(s), ".,;)")
	}
	return ""
}

var (
	yearOnlyRe = regexp.MustCompile(`^(?:19|20)\d\d$`)
	yearsRe    = regexp.MustCompile(`\b(?:19|20)\d\d[\s.\-]*(?:19|20)\d\d\b`)
)

// isDate reports whether digits are dates, such as "2011 - 2015" or
// "01.2019 - 12.2020", and not a phone number.
func isDate(s string) bool {
	if strings.HasPrefix(s, "+") {
		return false
	}
	if yearsRe.MatchString(s) {
		return true
	}
	hasYear := false
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
		if yearOnlyRe.MatchString(part) {
			hasYear = true
		} else if len(part) > 2 {
			return false
		}
	}
	return hasYear
}

func digitsOf(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// keyLabel names the kind of a stored key such as "email:a@b.c".
func keyLabel(key string) string {
	kind, _, _ := strings.Cut(key, ":")
	if kind == "doi" {
		return "DOI"
	}
	return kind
}
