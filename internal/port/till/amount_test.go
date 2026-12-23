package till_test

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/port/till"
	"github.com/luminyra/coin"
)

// written is what an amount reads, worked out without coin. Its lists are
// those of Stripe's page, less UGX, and the same as in till's console, in
// till's web/src/lib/money.ts: a customer's mail and an operator's screen
// must not differ by a hundred.
func written(minor int64, currency string) string {
	digits := 2
	switch strings.ToUpper(currency) {
	case "BIF", "CLP", "DJF", "GNF", "JPY", "KMF", "KRW", "MGA", "PYG", "RWF", "VND", "VUV", "XAF", "XOF", "XPF":
		digits = 0
	case "BHD", "JOD", "KWD", "OMR", "TND":
		digits = 3
	}
	s := strconv.FormatInt(minor, 10)
	sign := ""
	if minor < 0 {
		sign, s = "-", s[1:]
	}
	if digits == 0 {
		return sign + s
	}
	if len(s) <= digits {
		s = strings.Repeat("0", digits-len(s)+1) + s
	}
	return sign + s[:len(s)-digits] + "." + s[len(s)-digits:]
}

// currencies are every code of ISO 4217 with a minor unit, those without
// one, the withdrawn ones that Stripe still lists, and what is no currency.
func currencies() []string {
	out := []string{
		"XAU", "XAG", "XPD", "XPT", "XDR", "XSU", "XUA", "XBA", "XBB", "XBC", "XBD", "XTS", "XXX",
		"ANG", "BGN", "STD",
		"", " ", "PTS", "USDT", "US", "$", "币", "\xff", strings.Repeat("X", 100),
	}
	for c := range coin.All() {
		out = append(out, c.Code(), strings.ToLower(c.Code()))
	}
	return out
}

func TestAmountOfEveryCurrency(t *testing.T) {
	amounts := []int64{math.MinInt64, math.MaxInt64, 1 << 53, -(1 << 53), 0}
	for n := int64(1); n < math.MaxInt64/10; n *= 10 {
		amounts = append(amounts, n-1, n, n+1, 5*n, 1-n, -n, -n-1, -5*n)
	}
	for _, currency := range currencies() {
		for _, minor := range amounts {
			if got, want := till.Amount(minor, currency), written(minor, currency); got != want {
				t.Errorf("Amount(%d, %q) = %s; want %s", minor, currency, got, want)
			}
		}
	}
}

// The built-in texts take the amount as it is, in every language.
func TestAmountInEveryLanguage(t *testing.T) {
	set, err := templates.Load(templates.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{templates.TillReceipt.Name, templates.TillRefund.Name, templates.TillPaymentFailed.Name} {
		tmpl, _ := set.Template(name)
		for _, locale := range []string{"en", "zh-CN"} {
			for _, channel := range tmpl.Channels {
				for _, currency := range currencies() {
					for _, minor := range []int64{0, 5, -1234567, math.MaxInt64} {
						data := map[string]string{"amount": till.Amount(minor, currency), "currency": "CUR", "description": "d", "payment": "p", "plan": "pro", "url": "u"}
						got, err := set.Render(locale, tmpl, channel, data)
						if err != nil {
							t.Fatal(err)
						}
						data["amount"] = written(minor, currency)
						want, err := set.Render(locale, tmpl, channel, data)
						if err != nil {
							t.Fatal(err)
						}
						if got != want || !strings.Contains(got.Subject+got.Title+got.Text+got.Body, data["amount"]) {
							t.Errorf("%s %s %s, %d %q: %+v; want %+v", name, locale, channel, minor, currency, got, want)
						}
					}
				}
			}
		}
	}
}
