package main

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/language"
)

// usdFX converts through a table of USD per unit of each currency.
type usdFX struct {
	usd   map[string]float64
	calls int
}

func (f *usdFX) Rate(from, to string) (float64, string, error) {
	f.calls++
	from, to = canonicalCurrency(from), canonicalCurrency(to)
	a, okA := f.usd[from]
	b, okB := f.usd[to]
	if !okA || !okB {
		return 0, "", errors.New("no rate")
	}
	return a / b, "test", nil
}

var estimatePrices = map[string]bigMacPrice{
	"ES": {Name: "ES", Price: 5.5, Low: 5, High: 6, Currency: "EUR", Date: "2026-11-20"},
	"IT": {Name: "IT", Price: 5.9, Low: 5.9, High: 5.9, Currency: "EUR", Date: "2026-07-01"},
	"PT": {Name: "PT", Price: 5.1, Low: 5.1, High: 5.1, Currency: "EUR", Date: "2026-07-01"},
	"GR": {Name: "GR", Price: 5.0, Low: 5.0, High: 5.0, Currency: "EUR", Date: "2026-07-01"},
	"CH": {Name: "CH", Price: 7.3, Low: 7.3, High: 7.3, Currency: "CHF", Date: "2026-11-19"},
	"US": {Name: "US", Price: 6.0, Low: 6.0, High: 6.0, Currency: "USD", Date: "2026-09-30"},
	"MX": {Name: "MX", Price: 100, Low: 100, High: 100, Currency: "MXN", Date: "2026-07-01"},
	"JP": {Name: "JP", Price: 500, Low: 500, High: 500, Currency: "JPY", Date: "2026-07-01"},
}

var estimateFX = map[string]float64{"USD": 1, "EUR": 1.2, "CHF": 1.25, "MXN": 0.05, "JPY": 0.0065, "XOF": 0.002, "DKK": 0.16}

func TestEstimateUsesTheSubRegionInTheTerritorysCurrency(t *testing.T) {
	// Montenegro: no row; Southern Europe has ES, GR, IT, PT, all in EUR,
	// and Montenegro uses the euro.
	got, err := estimateBigMacPrice(estimatePrices, "ME", &usdFX{usd: estimateFX})
	if err != nil {
		t.Fatalf("estimate: %v", err)
	}
	if got.Currency != "EUR" || got.Price != (5.1+5.5)/2 || got.Low != 5 || got.High != 6 || got.Date != "2026-07-01" {
		t.Errorf("estimate = %+v, want the median of ES, GR, IT, PT in EUR", got)
	}
	if !strings.Contains(got.Name, "estimate") || !strings.Contains(got.Name, "ES, GR, IT, PT") || !strings.Contains(got.Name, "Southern Europe") {
		t.Errorf("name = %q, want it to say estimate and list ES, GR, IT, PT in Southern Europe", got.Name)
	}
}

func TestEstimateWidensUntilEnoughNeighbours(t *testing.T) {
	// Senegal: no row in Western Africa, Sub-Saharan Africa or Africa, so
	// the world median, converted into XOF.
	fx := &usdFX{usd: estimateFX}
	got, err := estimateBigMacPrice(estimatePrices, "SN", fx)
	if err != nil {
		t.Fatalf("estimate: %v", err)
	}
	if got.Currency != "XOF" || !strings.Contains(got.Name, "the world") {
		t.Fatalf("estimate = %+v, want a world median in XOF", got)
	}
	// In USD the rows are 3.25, 5, 6, 6, 6.12, 6.6, 7.08, 9.125 → median 6.06.
	if want := 6.06 / 0.002; math.Abs(got.Price-want) > 1e-6 {
		t.Errorf("price = %v XOF, want %v", got.Price, want)
	}

	// Greenland: Northern America has only US, so the Americas: US, MX.
	// Still under three, so the world again, in DKK.
	got, err = estimateBigMacPrice(estimatePrices, "GL", fx)
	if err != nil || got.Currency != "DKK" || !strings.Contains(got.Name, "the world") {
		t.Fatalf("estimate = %+v, %v; want a world median in DKK", got, err)
	}
}

func TestEstimateFallsBackToUSDWhenTheLocalCurrencyHasNoRate(t *testing.T) {
	// North Korea's KPW has no rate.
	got, err := estimateBigMacPrice(estimatePrices, "KP", &usdFX{usd: estimateFX})
	if err != nil || got.Currency != "USD" {
		t.Fatalf("estimate = %+v, %v; want a price in USD", got, err)
	}
}

func TestEstimateLeavesOutANeighbourWithoutRate(t *testing.T) {
	fx := map[string]float64{"USD": 1, "EUR": 1.2} // no CHF
	got, err := estimateBigMacPrice(estimatePrices, "LI", &usdFX{usd: fx})
	if err != nil {
		t.Fatalf("estimate: %v", err)
	}
	// Liechtenstein uses CHF, which has no rate: the estimate is in USD,
	// from the Europe rows other than CH.
	if strings.Contains(got.Name, "CH") || got.Currency != "USD" {
		t.Errorf("estimate = %+v, want USD with CH left out", got)
	}
}

func TestEstimateFailsWithoutAnyRate(t *testing.T) {
	if got, err := estimateBigMacPrice(estimatePrices, "SN", &usdFX{}); err == nil {
		t.Fatalf("estimate = %+v, want error", got)
	}
}

func TestEstimateConvertsEachCurrencyOnce(t *testing.T) {
	fx := &usdFX{usd: estimateFX}
	if _, err := estimateBigMacPrice(estimatePrices, "ME", fx); err != nil {
		t.Fatal(err)
	}
	if fx.calls != 1 {
		t.Errorf("%d FX requests for four EUR rows, want 1", fx.calls)
	}
}

func TestEstimateCacheReusesAnEstimateForADay(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	cache := &estimateCache{now: func() time.Time { return now }}
	fx := &usdFX{usd: estimateFX}
	if _, err := cache.get(estimatePrices, "ME", fx); err != nil {
		t.Fatal(err)
	}
	now = now.Add(23 * time.Hour)
	cache.get(estimatePrices, "ME", fx)
	if fx.calls != 1 {
		t.Fatalf("%d FX requests within a day, want 1", fx.calls)
	}
	now = now.Add(2 * time.Hour)
	cache.get(estimatePrices, "ME", fx)
	if fx.calls != 2 {
		t.Fatalf("%d FX requests after a day, want 2", fx.calls)
	}
}

// Every country and territory in ISO 3166-1 gets a price from the published
// price file, given rates for every currency.
func TestEveryTerritoryGetsAPrice(t *testing.T) {
	prices, err := parseBigMacPrices(bytes.NewReader(embeddedPrices))
	if err != nil {
		t.Fatal(err)
	}
	fx := anyFX{}
	n := 0
	for a := 'A'; a <= 'Z'; a++ {
		for b := 'A'; b <= 'Z'; b++ {
			code := string([]rune{a, b})
			region, err := language.ParseRegion(code)
			if err != nil || !region.IsCountry() || region.String() != code || code == "EU" || code == "UN" || code == "EZ" {
				continue
			}
			n++
			p, err := pickBigMacPrice(prices, code)
			if err != nil {
				p, err = estimateBigMacPrice(prices, code, fx)
			}
			if err != nil || !(p.Price > 0) || !isCurrencyCode(p.Currency) {
				t.Errorf("%s: %+v, %v", code, p, err)
			}
		}
	}
	if n < 240 {
		t.Errorf("only %d territories checked", n)
	}
}

// anyFX has a rate of 1 for every pair, as if every currency were known.
type anyFX struct{}

func (anyFX) Rate(from, to string) (float64, string, error) { return 1, "test", nil }

func TestDetectCountryTriesTheNextServiceAndReadsCountryCode(t *testing.T) {
	down := staticServer(t, 429, `{"error":"rate limited"}`)
	// ipwho.is gives the name in "country" and the code in "country_code".
	ipwho := staticServer(t, 200, `{"success":true,"country":"Senegal","country_code":"SN"}`)

	got, err := detectCountry(down.URL, ipwho.URL)
	if err != nil || got != "SN" {
		t.Fatalf("detectCountry = %q, %v; want SN", got, err)
	}
}

func TestLocalCurrency(t *testing.T) {
	for country, want := range map[string]string{"PR": "USD", "SN": "XOF", "GL": "DKK", "ME": "EUR", "CH": "CHF", "AQ": ""} {
		if got := localCurrency(country); got != want {
			t.Errorf("localCurrency(%s) = %q, want %q", country, got, want)
		}
	}
}
