package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// --- Pixa Markets ---
//
// Pixa Markets (https://pixa.markets) reports the WPIXA / SWAP.HIVE pool on
// Hive Engine and the WPIXA bridge. WPIXA is PIXA wrapped on Hive Engine; it
// counts as one native PIXA only while the bridge reports it open and fully
// covered by native PIXA reserves, so the market fails otherwise.
//
// A pool has no order book, so the fair value is read differently:
//
//  1. the 24-hour VWAP of the pool, SWAP.HIVE turnover / WPIXA traded, when
//     the day is complete and at least --impact-size PIXA traded, so a single
//     small swap cannot set it;
//  2. otherwise the pool's spot price, its SWAP.HIVE reserve / WPIXA reserve.
//     Moving it takes real capital against the reserves, and arbitrage
//     returns it.
//
// SWAP.HIVE is redeemable 1:1 for HIVE. HIVE is valued at Hive's median
// HBD per HIVE (condenser_api.get_current_median_history_price), counting one
// HBD as one USD as Hive does, so the quote is in USD.

const (
	defaultPixaMarketsURL = "https://pixa.markets"
	pixaMarketsPool       = "WPIXA:SWAP.HIVE"
	pixaMarketsMaxAge     = 15 * time.Minute // oldest pool or bridge reading accepted
)

var defaultHiveNodes = []string{"https://api.hive.blog", "https://api.openhive.network", "https://api.deathwing.me"}

// Set from --pixa-markets-url and --hive-rpc before the pairs are parsed.
var (
	pixaMarketsURL = defaultPixaMarketsURL
	hiveNodes      = defaultHiveNodes
)

type pixaMarketsMarket struct {
	baseURL   string
	hiveNodes []string
	now       func() time.Time
}

func newPixaMarketsMarket() pixaMarketsMarket {
	return pixaMarketsMarket{baseURL: strings.TrimRight(pixaMarketsURL, "/"), hiveNodes: hiveNodes, now: time.Now}
}

func (p pixaMarketsMarket) String() string { return "pixa.markets " + pixaMarketsPool }

// pixaBridge is GET {base}/api/bridge.
type pixaBridge struct {
	Symbol   string `json:"symbol"`
	Open     bool   `json:"open"`
	Reserves struct {
		Covered bool  `json:"covered"`
		At      int64 `json:"at"` // Unix ms
	} `json:"reserves"`
}

// pixaPools is GET {base}/api/pools.
type pixaPools struct {
	Venues map[string]struct {
		OK bool  `json:"ok"`
		At int64 `json:"at"` // Unix ms
	} `json:"venues"`
	Pools []struct {
		Venue  string                  `json:"venue"`
		ID     string                  `json:"id"`
		Exists bool                    `json:"exists"`
		Base   struct{ Symbol string } `json:"base"`
		Quote  struct{ Symbol string } `json:"quote"`
		Price  json.RawMessage         `json:"price"` // SWAP.HIVE per WPIXA
		Volume struct {
			Day struct {
				Base  json.RawMessage `json:"base"`  // WPIXA traded
				Quote json.RawMessage `json:"quote"` // SWAP.HIVE exchanged
				Since int64           `json:"since"`
				Whole bool            `json:"whole"`
			} `json:"day"`
		} `json:"volume"`
	} `json:"pools"`
}

func (p pixaMarketsMarket) fairQuote(impactSize, _ float64) (fairQuote, error) {
	q, err := p.read(impactSize)
	if err != nil {
		return fairQuote{}, fmt.Errorf("%s: %w", p, err)
	}
	return q, nil
}

func (p pixaMarketsMarket) read(impactSize float64) (fairQuote, error) {
	now := p.now()
	fresh := func(ms int64) bool {
		at := time.UnixMilli(ms)
		return ms > 0 && now.Sub(at) <= pixaMarketsMaxAge && at.Sub(now) <= 30*time.Second
	}

	var bridge pixaBridge
	if err := getJSON(p.baseURL+"/api/bridge", &bridge); err != nil {
		return fairQuote{}, fmt.Errorf("bridge: %w", err)
	}
	if bridge.Symbol != "WPIXA" || !bridge.Open {
		return fairQuote{}, errors.New("WPIXA bridge is closed or unconfirmed")
	}
	if !bridge.Reserves.Covered || !fresh(bridge.Reserves.At) {
		return fairQuote{}, errors.New("WPIXA bridge backing is unconfirmed or stale")
	}

	var book pixaPools
	if err := getJSON(p.baseURL+"/api/pools", &book); err != nil {
		return fairQuote{}, fmt.Errorf("pools: %w", err)
	}
	venue, ok := book.Venues["hive-engine"]
	if !ok || !venue.OK || !fresh(venue.At) {
		return fairQuote{}, errors.New("Hive Engine pool reading is unavailable or stale")
	}
	found := -1
	for i, pool := range book.Pools {
		if pool.Venue == "hive-engine" && pool.ID == pixaMarketsPool {
			found = i
			break
		}
	}
	if found < 0 {
		return fairQuote{}, fmt.Errorf("no %s pool in the reading", pixaMarketsPool)
	}
	pool := book.Pools[found]
	if !pool.Exists || pool.Base.Symbol != "WPIXA" || pool.Quote.Symbol != "SWAP.HIVE" {
		return fairQuote{}, fmt.Errorf("unexpected %s pool", pixaMarketsPool)
	}

	// Price in SWAP.HIVE per PIXA: the day's VWAP if enough traded, else spot.
	var hivePrice float64
	var how string
	dayBase, errB := jsonNumber(pool.Volume.Day.Base)
	dayQuote, errQ := jsonNumber(pool.Volume.Day.Quote)
	minVolume := math.Max(impactSize, 1)
	if pool.Volume.Day.Whole && errB == nil && errQ == nil && dayBase >= minVolume && dayQuote > 0 {
		hivePrice = dayQuote / dayBase
		how = fmt.Sprintf("24h VWAP %.6g HIVE over %g PIXA", hivePrice, dayBase)
	} else {
		spot, err := jsonNumber(pool.Price)
		if err != nil || !(spot > 0) || math.IsInf(spot, 0) {
			return fairQuote{}, errors.New("pool has no usable spot price")
		}
		hivePrice = spot
		traded := "an incomplete day"
		if pool.Volume.Day.Whole && errB == nil {
			traded = fmt.Sprintf("%g PIXA traded in 24h, under %g", dayBase, minVolume)
		}
		how = fmt.Sprintf("pool spot %.6g HIVE (%s)", spot, traded)
	}

	usdPerHive, err := hiveMedianUSD(p.hiveNodes)
	if err != nil {
		return fairQuote{}, err
	}
	return fairQuote{
		Price:    hivePrice * usdPerHive,
		Currency: "USD",
		Source:   p.String(),
		Detail:   fmt.Sprintf("%s, HIVE = %.6g USD (Hive median)", how, usdPerHive),
	}, nil
}

// hiveMedianUSD returns Hive's median price of a HIVE in HBD, counted as USD,
// from the first node that answers.
func hiveMedianUSD(nodes []string) (float64, error) {
	var errs []error
	for _, node := range nodes {
		raw, err := rpcCall(node, "condenser_api.get_current_median_history_price", []interface{}{})
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", node, err))
			continue
		}
		var r struct {
			Base  string `json:"base"`  // "0.230 HBD"
			Quote string `json:"quote"` // "1.000 HIVE"
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", node, err))
			continue
		}
		hbd, err1 := parseHiveAmount(r.Base, "HBD")
		hive, err2 := parseHiveAmount(r.Quote, "HIVE")
		if err := errors.Join(err1, err2); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", node, err))
			continue
		}
		usd := hbd / hive
		if !(usd >= 0.001 && usd <= 100) {
			errs = append(errs, fmt.Errorf("%s: median %g USD per HIVE is out of range", node, usd))
			continue
		}
		return usd, nil
	}
	if len(errs) == 0 {
		return 0, errors.New("Hive median price: no Hive node configured")
	}
	return 0, fmt.Errorf("Hive median price: %w", errors.Join(errs...))
}

// parseHiveAmount reads "1.234 HIVE" and checks the symbol.
func parseHiveAmount(s, symbol string) (float64, error) {
	num, sym, ok := strings.Cut(strings.TrimSpace(s), " ")
	if !ok || sym != symbol {
		return 0, fmt.Errorf("%q is not an amount of %s", s, symbol)
	}
	v, err := jsonNumber(json.RawMessage(num))
	if err != nil || !(v > 0) {
		return 0, fmt.Errorf("%q is not a positive amount", s)
	}
	return v, nil
}
