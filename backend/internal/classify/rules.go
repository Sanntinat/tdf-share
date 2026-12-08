package classify

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// detector looks for one kind of sensitive data in a text and returns how
// many valid matches it found.
type detector struct {
	kind     string
	category string
	level    Level
	re       *regexp.Regexp
	// valid filters out matches that look right but fail a checksum, so
	// a random 11 digit number is not reported as a CUIT.
	valid func(match string) bool
}

func (d detector) count(text string) int {
	n := 0
	for _, m := range d.re.FindAllString(text, -1) {
		if d.valid == nil || d.valid(m) {
			n++
		}
	}
	return n
}

var detectors = []detector{
	{
		kind: "private_key", category: "secrets", level: Restricted,
		re: regexp.MustCompile(`-----BEGIN (?:[A-Z]+ )?PRIVATE KEY-----`),
	},
	{
		kind: "aws_access_key", category: "secrets", level: Restricted,
		re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	},
	{
		kind: "credit_card", category: "financial", level: Restricted,
		re:    regexp.MustCompile(`\b(?:\d[ -]?){12,18}\d\b`),
		valid: luhnValid,
	},
	{
		// CBU: the 22 digit Argentine bank account number.
		kind: "cbu", category: "financial", level: Restricted,
		re:    regexp.MustCompile(`\b\d{22}\b`),
		valid: cbuValid,
	},
	{
		// CUIT and CUIL: Argentine tax and social security IDs.
		kind: "cuit_cuil", category: "pii", level: Confidential,
		re:    regexp.MustCompile(`\b(?:20|23|24|25|26|27|30|33|34)-?\d{8}-?\d\b`),
		valid: cuitValid,
	},
	{
		// DNI numbers are just 7 or 8 digits, so they only count next to
		// the word DNI. Otherwise every invoice number would be PII.
		kind: "dni", category: "pii", level: Confidential,
		re: regexp.MustCompile(`(?i)\bD\.?N\.?I\.?\s*(?:N[°º.o]*\s*)?:?\s*\d{1,2}\.?\d{3}\.?\d{3}\b`),
	},
	{
		kind: "email", category: "pii", level: Internal,
		re: regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`),
	},
	{
		kind: "confidential_marking", category: "marking", level: Confidential,
		re: regexp.MustCompile(`(?i)\b(?:confidencial|confidential|strictly private|uso interno restringido|NDA)\b`),
	},
}

// Rules is a classifier that only uses regular expressions and checksums.
// It is fast, works offline and never sends data anywhere, so it is the
// baseline every deployment gets.
type Rules struct {
	// Default is the level given to documents with no findings. Internal
	// is a safer default than Public: a user has to lower it on purpose.
	Default Level
}

// NewRules returns a rule classifier with Internal as the default level.
func NewRules() *Rules {
	return &Rules{Default: Internal}
}

// Classify implements Classifier.
func (r *Rules) Classify(_ context.Context, doc Document) (Result, error) {
	res := Result{Level: r.Default, Source: "rules", Findings: []Finding{}, Categories: []string{}}
	var reasons []string
	for _, d := range detectors {
		n := d.count(doc.Text)
		if n == 0 {
			continue
		}
		res.Findings = append(res.Findings, Finding{Kind: d.kind, Count: n})
		if !slices.Contains(res.Categories, d.category) {
			res.Categories = append(res.Categories, d.category)
		}
		res.Level = max(res.Level, d.level)
		reasons = append(reasons, fmt.Sprintf("%d %s", n, strings.ReplaceAll(d.kind, "_", " ")))
	}
	if len(reasons) == 0 {
		res.Reason = "no sensitive data found by the rules"
	} else {
		res.Reason = "found " + strings.Join(reasons, ", ")
	}
	return res, nil
}

func digitsOnly(s string) []int {
	out := make([]int, 0, len(s))
	for _, c := range s {
		if c >= '0' && c <= '9' {
			out = append(out, int(c-'0'))
		}
	}
	return out
}

// luhnValid checks the Luhn checksum used by payment card numbers.
func luhnValid(s string) bool {
	d := digitsOnly(s)
	if len(d) < 13 || len(d) > 19 {
		return false
	}
	sum := 0
	for i := range d {
		v := d[len(d)-1-i]
		if i%2 == 1 {
			v *= 2
			if v > 9 {
				v -= 9
			}
		}
		sum += v
	}
	return sum%10 == 0
}

// cuitValid checks the mod 11 check digit of a CUIT or CUIL.
func cuitValid(s string) bool {
	d := digitsOnly(s)
	if len(d) != 11 {
		return false
	}
	weights := [10]int{5, 4, 3, 2, 7, 6, 5, 4, 3, 2}
	sum := 0
	for i, w := range weights {
		sum += d[i] * w
	}
	check := 11 - sum%11
	switch check {
	case 11:
		check = 0
	case 10:
		return false
	}
	return check == d[10]
}

// cbuValid checks both check digits of a CBU: one for the bank and branch
// block (first 8 digits) and one for the account block (last 14).
func cbuValid(s string) bool {
	d := digitsOnly(s)
	if len(d) != 22 {
		return false
	}
	return cbuBlockValid(d[:8], []int{7, 1, 3, 9, 7, 1, 3}) &&
		cbuBlockValid(d[8:], []int{3, 9, 7, 1, 3, 9, 7, 1, 3, 9, 7, 1, 3})
}

func cbuBlockValid(block, weights []int) bool {
	sum := 0
	for i, w := range weights {
		sum += block[i] * w
	}
	check := (10 - sum%10) % 10
	return check == block[len(block)-1]
}
