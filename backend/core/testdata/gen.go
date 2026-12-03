package testdata

import (
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The date range used when nothing says otherwise. It is fixed, so a seed does not depend on the clock.
var (
	defaultFrom = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	defaultTo   = time.Date(2025, 12, 31, 23, 59, 59, 0, time.UTC)
)

// nameRules pick a text generator from the column name (first match wins).
var nameRules = []struct {
	re  *regexp.Regexp
	gen string
}{
	{regexp.MustCompile(`e_?mail`), "email"},
	{regexp.MustCompile(`first_?name|given_?name|fname|forename`), "firstName"},
	{regexp.MustCompile(`last_?name|sur_?name|family_?name|lname`), "lastName"},
	{regexp.MustCompile(`user_?name|login|handle|nick`), "username"},
	{regexp.MustCompile(`full_?name|contact|owner|author|customer|person|employee|^name$|_name$`), "name"},
	{regexp.MustCompile(`phone|mobile|^tel`), "phone"},
	{regexp.MustCompile(`city|town`), "city"},
	{regexp.MustCompile(`country`), "country"},
	{regexp.MustCompile(`address|street`), "address"},
	{regexp.MustCompile(`url|website|link|homepage`), "url"},
	{regexp.MustCompile(`uuid|guid`), "uuid"},
	{regexp.MustCompile(`(^|_)ip(_|$)|ip_?address`), "ip"},
	{regexp.MustCompile(`desc|comment|note|body|summary|bio|content|message|remark|detail`), "sentence"},
	{regexp.MustCompile(`title|subject|headline|label`), "words"},
}

// intRules pick a default integer range from the column name.
var intRules = []struct {
	re       *regexp.Regexp
	min, max int64
}{
	{regexp.MustCompile(`^age$|_age$`), 18, 90},
	{regexp.MustCompile(`year`), 1990, 2030},
	{regexp.MustCompile(`rating|score|stars|grade`), 1, 5},
	{regexp.MustCompile(`qty|quantity|count|stock|units|number_of|^num_`), 1, 100},
	{regexp.MustCompile(`percent|pct`), 0, 100},
}

var decimalName = regexp.MustCompile(`price|amount|total|cost|salary|balance|fee|revenue|tax|discount`)

var boolName = regexp.MustCompile(`^(is|has|can|should|was)_|active|enabled|flag|verified|deleted|archived|visible|published`)

// textGen writes one text value; the generator may use any number of draws from r.
type textGen func(r *rng) string

func lower(s string) string { return strings.ToLower(s) }

func digits(r *rng, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('0' + r.intn(10))
	}
	return string(b)
}

func capitalise(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func uuidText(hi, lo uint64) string {
	hi = hi&^0xf000 | 0x4000 // version 4
	lo = lo&^(3<<62) | 2<<62 // variant 10
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", hi>>32, hi>>16&0xffff, hi&0xffff, lo>>48, lo&0xffffffffffff)
}

// textGens are the named text generators. email is handled apart because it needs the suffix inside the address.
var textGens = map[string]textGen{
	"word":      func(r *rng) string { return r.pick(words) },
	"words":     func(r *rng) string { return capitalise(r.pick(words)) + " " + r.pick(words) },
	"text":      func(r *rng) string { return capitalise(r.pick(words)) + " " + r.pick(words) + " " + r.pick(words) },
	"firstName": func(r *rng) string { return r.pick(firstNames) },
	"lastName":  func(r *rng) string { return r.pick(lastNames) },
	"name":      func(r *rng) string { return r.pick(firstNames) + " " + r.pick(lastNames) },
	"username":  func(r *rng) string { return lower(r.pick(firstNames)) + "_" + lower(r.pick(lastNames)) },
	"phone":     func(r *rng) string { return "+1-555-" + digits(r, 3) + "-" + digits(r, 4) },
	"city":      func(r *rng) string { return r.pick(cities) },
	"country":   func(r *rng) string { return r.pick(countries) },
	"address": func(r *rng) string {
		return strconv.Itoa(int(r.between(1, 999))) + " " + r.pick(streets) + " " + r.pick(streetKind)
	},
	"url": func(r *rng) string { return "https://www." + r.pick(words) + "." + r.pick(tlds) + "/" + r.pick(words) },
	"ip": func(r *rng) string {
		return fmt.Sprintf("10.%d.%d.%d", r.between(0, 255), r.between(0, 255), r.between(1, 254))
	},
	"sentence": func(r *rng) string {
		n := int(r.between(5, 9))
		parts := make([]string, n)
		for i := range parts {
			parts[i] = r.pick(words)
		}
		return capitalise(strings.Join(parts, " ")) + "."
	},
}

func emailGen(r *rng) (local, domainPart string) {
	return lower(r.pick(firstNames)) + "." + lower(r.pick(lastNames)), r.pick(tlds)
}

// fit cuts s to at most n characters (n of 0 means no limit).
func fit(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// formatDecimal writes scaled (a number times 10^scale) with scale decimal places.
func formatDecimal(scaled int64, scale int) string {
	neg := scaled < 0
	u := uint64(scaled) //nolint:gosec // negated below when negative
	if neg {
		u = -u
	}
	s := strconv.FormatUint(u, 10)
	if scale > 0 {
		for len(s) <= scale {
			s = "0" + s
		}
		s = s[:len(s)-scale] + "." + s[len(s)-scale:]
	}
	if neg {
		return "-" + s
	}
	return s
}

func pow10(n int) int64 {
	p := int64(1)
	for range n {
		p *= 10
	}
	return p
}

// parseScaled reads a decimal number as an integer times 10^scale (rounded).
func parseScaled(s string, scale int) (int64, error) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	return int64(math.Round(f * float64(pow10(scale)))), nil
}

// parseTime reads YYYY-MM-DD or YYYY-MM-DD HH:MM:SS as UTC.
func parseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a date (use YYYY-MM-DD or YYYY-MM-DD HH:MM:SS)", s)
}

func bytesText(raw []byte) string { return `\x` + hex.EncodeToString(raw) }
