package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// pixaMarketsFixture serves /api/bridge and /api/pools, shaped like Pixa
// Markets' readings, and a Hive node answering the median price.
type pixaMarketsFixture struct {
	now                                 time.Time
	bridgeOpen, covered, venueOK, whole bool
	readingAge                          time.Duration
	dayBase, dayQuote, price            string
	median                              string // HBD per 1.000 HIVE
}

func newPixaFixture(now time.Time) *pixaMarketsFixture {
	return &pixaMarketsFixture{now: now, bridgeOpen: true, covered: true, venueOK: true, whole: true,
		readingAge: time.Minute, dayBase: "2000", dayQuote: "1600", price: "0.830465", median: "0.250 HBD"}
}

func (f *pixaMarketsFixture) market(t *testing.T) pixaMarketsMarket {
	at := f.now.Add(-f.readingAge).UnixMilli()
	markets := handlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/bridge":
			fmt.Fprintf(w, `{"symbol":"WPIXA","open":%v,"reserves":{"covered":%v,"at":%d}}`, f.bridgeOpen, f.covered, at)
		case "/api/pools":
			fmt.Fprintf(w, `{"venues":{"hive-engine":{"ok":%v,"at":%d}},"pools":[
				{"venue":"tribaldex","id":"WPIXA:SWAP.HIVE","exists":true,"base":{"symbol":"WPIXA"},"quote":{"symbol":"SWAP.HIVE"},"price":"9"},
				{"venue":"hive-engine","id":"WPIXA:SWAP.HIVE","exists":true,"base":{"symbol":"WPIXA"},"quote":{"symbol":"SWAP.HIVE"},
				 "price":%q,"volume":{"day":{"base":%q,"quote":%q,"since":%d,"whole":%v}}}]}`,
				f.venueOK, at, f.price, f.dayBase, f.dayQuote, at-86400000, f.whole)
		default:
			http.NotFound(w, r)
		}
	})
	hive := handlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Method string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.Method != "condenser_api.get_current_median_history_price" {
			t.Errorf("hive method %q", req.Method)
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"base":%q,"quote":"1.000 HIVE"}}`, f.median)
	})
	return pixaMarketsMarket{baseURL: markets.URL, hiveNodes: []string{hive.URL}, now: func() time.Time { return f.now }}
}

func TestPixaMarketsUsesTheDayVWAPInUSD(t *testing.T) {
	f := newPixaFixture(time.Now())
	q, err := f.market(t).fairQuote(1000, 0.25)
	if err != nil {
		t.Fatalf("fairQuote: %v", err)
	}
	// 1600 HIVE / 2000 PIXA = 0.8 HIVE, at 0.25 USD per HIVE.
	if !near(q.Price, 0.2) || q.Currency != "USD" {
		t.Errorf("quote = %v %s, want 0.2 USD", q.Price, q.Currency)
	}
	if !strings.Contains(q.Detail, "VWAP") {
		t.Errorf("detail %q does not say VWAP", q.Detail)
	}
}

func TestPixaMarketsFallsBackToPoolSpotOnALowVolumeDay(t *testing.T) {
	for name, tweak := range map[string]func(*pixaMarketsFixture){
		"thin day":       func(f *pixaMarketsFixture) { f.dayBase, f.dayQuote = "10", "1" },
		"incomplete day": func(f *pixaMarketsFixture) { f.whole = false },
	} {
		f := newPixaFixture(time.Now())
		tweak(f)
		q, err := f.market(t).fairQuote(1000, 0.25)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !near(q.Price, 0.830465*0.25) || !strings.Contains(q.Detail, "spot") {
			t.Errorf("%s: quote = %v (%s), want the pool spot 0.830465 HIVE at 0.25 USD", name, q.Price, q.Detail)
		}
	}
}

func TestPixaMarketsFailsClosed(t *testing.T) {
	for name, tweak := range map[string]func(*pixaMarketsFixture){
		"bridge closed":   func(f *pixaMarketsFixture) { f.bridgeOpen = false },
		"not covered":     func(f *pixaMarketsFixture) { f.covered = false },
		"venue down":      func(f *pixaMarketsFixture) { f.venueOK = false },
		"stale reading":   func(f *pixaMarketsFixture) { f.readingAge = time.Hour },
		"no spot price":   func(f *pixaMarketsFixture) { f.whole, f.price = false, "0" },
		"bad hive median": func(f *pixaMarketsFixture) { f.median = "0.250 HIVE" },
	} {
		f := newPixaFixture(time.Now())
		tweak(f)
		if q, err := f.market(t).fairQuote(1000, 0.25); err == nil {
			t.Errorf("%s: got %v, want an error", name, q)
		}
	}
}

func TestDefaultPairsTakeCoinstoreAndPixaMarkets(t *testing.T) {
	var pairs pairList
	pairs.Set(defaultPair)
	var got []string
	for _, spec := range pairs {
		m, err := parsePair(spec)
		if err != nil {
			t.Fatalf("parsePair(%q): %v", spec, err)
		}
		got = append(got, m.String())
	}
	if want := "coinstore PIXAUSDT,pixa.markets WPIXA:SWAP.HIVE"; strings.Join(got, ",") != want {
		t.Errorf("default markets = %v, want %s", got, want)
	}
	for _, spec := range []string{"pixa.markets:wpixa:swap.hive", "pixa-markets:WPIXA:SWAP.HIVE"} {
		if _, err := parsePair(spec); err != nil {
			t.Errorf("parsePair(%q): %v", spec, err)
		}
	}
	if _, err := parsePair("pixamarkets:PIXA:HBD"); err == nil {
		t.Error("parsePair(pixamarkets:PIXA:HBD): want error")
	}
}

func TestFeedAveragesBothMarketsAndKeepsOneWhenTheOtherFails(t *testing.T) {
	f := newPixaFixture(time.Now())
	pixa := f.market(t) // 0.2 USD
	book := handlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"data":{"b":[["0.099","5000"]],"a":[["0.101","5000"]]}}`)) // 0.1 USDT
	})
	coin := coinstoreMarket{symbol: "PIXAUSDT", quote: "USDT", baseURL: book.URL + "/"}
	bm := bigMacPrice{Price: 6, Currency: "USD", Name: "US"}

	quotes, errs := fetchFairQuotes([]market{coin, pixa}, 1000, 0.25)
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	res, err := computeFeed(bm, quotes, newFXChain(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !near(res.PixaLocal, 0.15) || !near(res.PixaPerPXS, 40) {
		t.Errorf("PIXA = %v, ratio = %v; want the mean 0.15 USD and 40 PIXA per PXS", res.PixaLocal, res.PixaPerPXS)
	}

	f.bridgeOpen = false
	quotes, errs = fetchFairQuotes([]market{coin, pixa}, 1000, 0.25)
	if len(quotes) != 1 || len(errs) != 1 || quotes[0].Source != coin.String() {
		t.Fatalf("with the bridge closed: quotes %v, errors %v; want Coinstore alone", quotes, errs)
	}
}
