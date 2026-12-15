package main

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/currency"
	"golang.org/x/text/language"
)

// A country or territory with no row in the price file still gets a Big Mac
// price, so the feed runs wherever the witness is: an estimate from the
// nearest countries that have one, in the territory's own currency.
//
//  1. Its currency is the one ISO 4217 assigns to the territory (XOF in
//     Senegal, DKK in Greenland, USD in Puerto Rico).
//  2. Its neighbours are the countries with a row in its UN M49 sub-region
//     (Western Africa, Southern Europe, …). With fewer than
//     minEstimateNeighbours there, the search widens to the intermediate
//     region (Latin America and the Caribbean, Sub-Saharan Africa), then the
//     continent, then the world.
//  3. Each neighbour's price is converted into the territory's currency at
//     today's rate, and the estimate is their median. A neighbour without a
//     rate is left out, but minEstimateNeighbours must remain. If no rate into that
//     currency is available, the estimate is given in USD instead: the feed
//     is a ratio, so the currency of the Big Mac does not change it.
//
// An estimate is never written to the price file. A reported price replaces
// it as soon as its row is published.

// minEstimateNeighbours is how many rows a region needs before its median is
// used. One or two countries would make the estimate one country's price.
const minEstimateNeighbours = 3

// estimateMaxAge is how long an estimate is reused. FX rates move once per
// business day, so one estimate a day costs a handful of FX requests instead
// of dozens every round.
const estimateMaxAge = 24 * time.Hour

type m49Region struct {
	code string
	name string
}

// m49Tiers lists the UN M49 regions, narrowest tier first. A territory
// belongs to at most one region per tier.
var m49Tiers = [][]m49Region{
	{ // sub-regions
		{"005", "South America"}, {"011", "Western Africa"}, {"013", "Central America"},
		{"014", "Eastern Africa"}, {"015", "Northern Africa"}, {"017", "Middle Africa"},
		{"018", "Southern Africa"}, {"021", "Northern America"}, {"029", "the Caribbean"},
		{"030", "Eastern Asia"}, {"034", "Southern Asia"}, {"035", "South-eastern Asia"},
		{"039", "Southern Europe"}, {"053", "Australia and New Zealand"}, {"054", "Melanesia"},
		{"057", "Micronesia"}, {"061", "Polynesia"}, {"143", "Central Asia"},
		{"145", "Western Asia"}, {"151", "Eastern Europe"}, {"154", "Northern Europe"},
		{"155", "Western Europe"},
	},
	{ // intermediate regions
		{"419", "Latin America and the Caribbean"}, {"202", "Sub-Saharan Africa"},
	},
	{ // continents
		{"002", "Africa"}, {"009", "Oceania"}, {"019", "the Americas"}, {"142", "Asia"}, {"150", "Europe"},
	},
	{ // everything
		{"001", "the world"},
	},
}

// localCurrency returns the ISO 4217 currency of a country or territory, or
// "" if it has none (Antarctica).
func localCurrency(country string) string {
	region, err := language.ParseRegion(country)
	if err != nil {
		return ""
	}
	unit, ok := currency.FromRegion(region)
	if !ok || unit.String() == "XXX" {
		return ""
	}
	return unit.String()
}

// neighbourRows returns the rows of the narrowest M49 region around country
// that has at least minEstimateNeighbours of them, sorted by country code,
// and the region's name.
func neighbourRows(prices map[string]bigMacPrice, country string) ([]bigMacPrice, string, error) {
	region, err := language.ParseRegion(country)
	if err != nil {
		return nil, "", fmt.Errorf("unknown country code %q", country)
	}
	for _, tier := range m49Tiers {
		for _, r := range tier {
			group := language.MustParseRegion(r.code)
			if !group.Contains(region) {
				continue
			}
			var rows []bigMacPrice
			for code, p := range prices {
				if code == country {
					continue
				}
				if cr, err := language.ParseRegion(code); err == nil && group.Contains(cr) {
					rows = append(rows, p)
				}
			}
			if len(rows) >= minEstimateNeighbours {
				sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
				return rows, r.name, nil
			}
		}
	}
	return nil, "", fmt.Errorf("fewer than %d countries in the price file", minEstimateNeighbours)
}

// estimateBigMacPrice estimates the Big Mac price of a country that has no
// row, as described at the top of this file.
func estimateBigMacPrice(prices map[string]bigMacPrice, country string, fx fxSource) (bigMacPrice, error) {
	rows, regionName, err := neighbourRows(prices, country)
	if err != nil {
		return bigMacPrice{}, fmt.Errorf("cannot estimate a Big Mac price for %s: %w", country, err)
	}

	targets := []string{}
	if c := localCurrency(country); c != "" {
		targets = append(targets, c)
	}
	if len(targets) == 0 || targets[0] != "USD" {
		targets = append(targets, "USD")
	}

	var lastErr error
	for i, target := range targets {
		est, err := convertedMedian(rows, target, fx)
		if err != nil {
			lastErr = err
			if i+1 < len(targets) {
				log.Printf("WARNING: Big Mac estimate for %s: no rate into %s (%v); estimating in %s instead", country, target, err, targets[i+1])
			}
			continue
		}
		codes := make([]string, len(est.used))
		for j, p := range est.used {
			codes[j] = p.Name
		}
		list := strings.Join(codes, ", ")
		if len(codes) > 8 {
			list = fmt.Sprintf("%d countries", len(codes))
		}
		return bigMacPrice{
			Name:     fmt.Sprintf("%s (estimate: median of %s in %s)", country, list, regionName),
			Price:    est.median,
			Low:      est.low,
			High:     est.high,
			Currency: target,
			Date:     est.oldest,
		}, nil
	}
	return bigMacPrice{}, fmt.Errorf("cannot estimate a Big Mac price for %s: %w", country, lastErr)
}

type convertedRows struct {
	used              []bigMacPrice
	median, low, high float64
	oldest            string
}

// convertedMedian converts each row into target and takes the median. A row
// whose currency has no rate is left out; at least minEstimateNeighbours must
// convert, so an FX outage cannot turn the estimate into one country's price.
func convertedMedian(rows []bigMacPrice, target string, fx fxSource) (convertedRows, error) {
	var out convertedRows
	rates := map[string]float64{}
	failed := map[string]error{}
	var values []float64
	for _, p := range rows {
		rate, ok := rates[p.Currency]
		if !ok {
			if _, bad := failed[p.Currency]; bad {
				continue
			}
			r, _, err := fx.Rate(p.Currency, target)
			if err == nil && (!(r > 0) || math.IsInf(r, 0)) {
				err = fmt.Errorf("bad rate %v", r)
			}
			if err != nil {
				failed[p.Currency] = err
				continue
			}
			rates[p.Currency], rate = r, r
		}
		values = append(values, p.Price*rate)
		low, high := p.Low*rate, p.High*rate
		if out.low == 0 || low < out.low {
			out.low = low
		}
		if high > out.high {
			out.high = high
		}
		if out.oldest == "" || p.Date < out.oldest {
			out.oldest = p.Date
		}
		out.used = append(out.used, p)
	}
	if len(values) < minEstimateNeighbours {
		var codes []string
		for c := range failed {
			codes = append(codes, c)
		}
		sort.Strings(codes)
		return out, fmt.Errorf("%d of %d neighbours convert into %s, %d needed (no rate from %s)", len(values), len(rows), target, minEstimateNeighbours, strings.Join(codes, ", "))
	}
	out.median = median(values)
	return out, nil
}

// estimateCache keeps one estimate for estimateMaxAge, so FX is asked once a
// day rather than every round.
type estimateCache struct {
	mu      sync.Mutex
	country string
	price   bigMacPrice
	at      time.Time
	now     func() time.Time
}

func (c *estimateCache) get(prices map[string]bigMacPrice, country string, fx fxSource) (bigMacPrice, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	if c.country == country && !c.at.IsZero() && now().Sub(c.at) < estimateMaxAge {
		return c.price, nil
	}
	p, err := estimateBigMacPrice(prices, country, fx)
	if err != nil {
		return bigMacPrice{}, err
	}
	c.country, c.price, c.at = country, p, now()
	return p, nil
}
