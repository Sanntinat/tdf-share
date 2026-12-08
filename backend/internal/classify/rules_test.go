package classify

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestRulesClassify(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		text     string
		want     Level
		kinds    []string
		category string
	}{
		{name: "plain text stays internal", text: "Minutes of the weekly sync. Next steps: ship the beta.", want: Internal},
		{name: "valid card is restricted", text: "Card: 4111 1111 1111 1111", want: Restricted, kinds: []string{"credit_card"}, category: "financial"},
		{name: "card failing luhn is ignored", text: "Order 4111 1111 1111 1112", want: Internal},
		{name: "valid CUIT is confidential", text: "CUIT 20-12345678-6", want: Confidential, kinds: []string{"cuit_cuil"}, category: "pii"},
		{name: "CUIT with wrong check digit is ignored", text: "CUIT 20-12345678-5", want: Internal},
		{name: "DNI needs the keyword", text: "DNI: 30.123.456", want: Confidential, kinds: []string{"dni"}},
		{name: "bare 8 digit number is not a DNI", text: "Invoice 30123456", want: Internal},
		{name: "valid CBU is restricted", text: "CBU 2850590940090418135201", want: Restricted, kinds: []string{"cbu"}},
		{name: "private key is restricted", text: "-----BEGIN RSA PRIVATE KEY-----\nMIIE...", want: Restricted, kinds: []string{"private_key"}, category: "secrets"},
		{name: "aws key is restricted", text: "key=AKIAIOSFODNN7EXAMPLE", want: Restricted, kinds: []string{"aws_access_key"}},
		{name: "email alone is internal", text: "write to ana@example.com", want: Internal, kinds: []string{"email"}},
		{name: "confidential marking", text: "CONFIDENCIAL - no distribuir", want: Confidential, kinds: []string{"confidential_marking"}},
		{name: "highest level wins", text: "ana@example.com 4111111111111111", want: Restricted, kinds: []string{"credit_card", "email"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := NewRules().Classify(context.Background(), Document{Text: tt.text})
			if err != nil {
				t.Fatal(err)
			}
			if res.Level != tt.want {
				t.Errorf("level = %s, want %s (reason: %s)", res.Level, tt.want, res.Reason)
			}
			for _, k := range tt.kinds {
				if !hasKind(res, k) {
					t.Errorf("missing finding %q in %+v", k, res.Findings)
				}
			}
			if tt.kinds == nil && len(res.Findings) != 0 {
				t.Errorf("unexpected findings %+v", res.Findings)
			}
			if tt.category != "" && !slices.Contains(res.Categories, tt.category) {
				t.Errorf("categories %v missing %q", res.Categories, tt.category)
			}
		})
	}
}

func TestResultNeverContainsMatchedValues(t *testing.T) {
	t.Parallel()
	res, err := NewRules().Classify(context.Background(), Document{Text: "card 4111111111111111 cuit 20-12345678-6"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"4111111111111111", "12345678"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("result leaks %q: %s", secret, b)
		}
	}
}

func TestLevelJSONRoundTrip(t *testing.T) {
	t.Parallel()
	for l := Public; l <= Restricted; l++ {
		b, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		var got Level
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if got != l {
			t.Errorf("round trip %s -> %s", l, got)
		}
	}
	var l Level
	if err := json.Unmarshal([]byte(`"top-secret"`), &l); err == nil {
		t.Error("expected error for unknown level")
	}
}

func FuzzRulesClassify(f *testing.F) {
	f.Add("CUIT 20-12345678-6 4111 1111 1111 1111")
	f.Add("DNI Nº 1.234.567")
	f.Add("\x00\xff")
	f.Fuzz(func(t *testing.T, text string) {
		res, err := NewRules().Classify(context.Background(), Document{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		if res.Level < Internal || res.Level > Restricted {
			t.Fatalf("level out of range: %d", res.Level)
		}
	})
}

func hasKind(r Result, kind string) bool {
	return slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.Kind == kind })
}
