# bigmac-feed

Price feed publisher for [Pixagram](https://pixagram.com) witnesses.

The feed values 1 PXS at the price of one Big Mac in the country the feeder runs in, and publishes how many PIXA that is:

```
1.000 PXS = N PIXA        N = Big Mac price / PIXA fair value, both in the Big Mac's currency
```

## Currency agnostic

No currency is privileged. The Big Mac is priced in the **local currency** of its country (6.99 EUR in Germany, 500 JPY in Japan, 5,700 KRW in South Korea), and PIXA is valued on **any market**, in whatever currency that market quotes it (USDT on Coinstore, HIVE on the Pixa Markets pool). When the two currencies differ, the PIXA fair value is converted into the Big Mac's currency at today's rate. N is a pure ratio of a Big Mac to PIXA: routing it through USD, CHF or EUR gives the same result. The chain's median across witnesses then aims PXS at a world-median Big Mac.

Stablecoins count as the fiat they track (USDT, USDC, FDUSD, DAI… → USD; EURC, EURT → EUR; XCHF, ZCHF → CHF). FX rates come from the ECB reference rates via [Frankfurter](https://frankfurter.dev) (about 30 currencies) and, for the other Big Mac currencies (ARS, EGP, VND, PKR, UAH…), from [ExchangeRate-API](https://www.exchangerate-api.com) ([Rates By Exchange Rate API](https://www.exchangerate-api.com)). Neither needs a key. The last good rate is reused for up to `--fx-max-age` if both are down.

## Price data

The Big Mac prices are Pixa's own file, kept in this repository. Until v1.3.0 the feed read The Economist's Big Mac index directly. Now a country nobody has read yet starts from The Economist's latest edition, sourced as such, and a reading in the McDonald's app replaces it.

| File | Holds | Read by |
|---|---|---|
| [`latest.csv`](latest.csv) | The **pick-up price**: what the restaurant itself charges at the counter, at the kiosk or in the McDonald's app | the feed, and [pixa.org](https://pixa.org/bigmac.html) |
| [`delivery.csv`](delivery.csv) | The **delivery price**: what delivery apps such as Uber Eats list, before their fees | pixa.org only, for comparison |

The two are different prices. A delivery app has its own price list for the same restaurant, usually higher: in Germany the usual pick-up price is 6.99 EUR while Uber Eats lists 7.69 EUR in Berlin. The feed uses the pick-up price only.

Both files have the same columns:

| Column | Meaning |
|---|---|
| `country_code` | ISO 3166-1 alpha-2 code. One row per country, in alphabetical order |
| `currency_code` | ISO 4217 code of the currency the prices are in, the country's own |
| `low`, `high` | The lowest and the highest price observed |
| `median` | The median of the prices observed. This is the price the feed uses |
| `date` | The day the prices were observed, `YYYY-MM-DD`; for a row that combines several days, the latest. For `delivery.csv`, the day the page was read: a page read through a search engine can be an older copy |
| `sources` | Where each price was read, separated by ` \| ` |

The rules:

- **The burger on its own**, never the menu or meal. In France that is the Big Mac under "Nos produits à l'unité".
- **The price a customer pays**, taxes included where the country shows prices that way.
- **A source someone else can check**: McDonald's own price list or announcement, a count of restaurant prices that says how it was made, a press report of a restaurant price, a price a witness read in the McDonald's app or at the counter, with the place and the day, or, for a country nobody has read yet, The Economist's latest Big Mac index.
- **No row without a source.** A country nobody has a pick-up price for is left out of the file, and no other country's price is written in for it. The feed estimates its price at run time instead (see [Countries and territories without a row](#countries-and-territories-without-a-row)).

`go test ./...` checks both files against these rules.

Rows sourced to The Economist use data from [TheEconomist/big-mac-data](https://github.com/TheEconomist/big-mac-data), © The Economist, licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Only the local price and the edition date are taken; the euro area members come from its per-country source data, since its index has one row for the whole euro area. India is left out: the Big Mac is not sold there, and The Economist uses another burger.

### Reporting a price

Read the price of a Big Mac on its own at your restaurant: in the McDonald's app, choose the restaurant and open the Big Mac; or read the menu board. In Switzerland the app shows prices without an account. Several restaurants make a better row than one: `low` and `high` are the extremes, `median` the middle.

Then either:

- [open a price report](https://github.com/pixagram-blockchain/bigmac-feed/issues/new?template=price.yml): a short form for the country, the restaurants, the prices and the day; or
- open a pull request that adds or updates your country's row in `latest.csv`, with the restaurant, the day and the price in `sources`, and run `go test ./...`.

Until your country has a row, the feed uses an estimate from its region; to use the price you pay instead, state it with `--bigmac-price`.

## Fair value, not the last trade

The last trade is not a price. On a thin book, a single 1-PIXA market order can print anywhere: on 30 Oct 2026 the last PIXAUSDT trade was a 1-PIXA sell at 0.0367 while the book stood at 0.1339 bid / 0.145 ask. A feed that follows it lets anyone move the PXS conversion rate for a few cents. So the feed reads the **order book** and values PIXA at its fair value:

1. **Impact prices.** The average price of selling `--impact-size` PIXA (default 1000) into the bids, and of buying as many from the asks. If a side holds less, the feed uses what that side holds. A dust order at the top of the book barely counts.
2. **Impact mid.** The average of the two impact prices.
3. **Bounded by the spread.** The impact mid is held between the best bid and the best ask, since a fair price outside the spread could be traded against at once. This also keeps a thin side, such as a few asks far above the market, from dragging the value away.

The book must be two-sided and not crossed, and its spread must be at most `--max-spread` of the mid (default 25 %). Otherwise there is no fair value. With several `--pair` markets, each is converted into the Big Mac's currency and the median is used. A market that gives no fair value in a round is left out of it, so the feed carries on from the other ones.

## Markets

By default the feed reads two markets: `coinstore:PIXAUSDT` and `pixamarkets:WPIXA:SWAP.HIVE`. When both give a fair value, the feed uses their median, which for two markets is their average. When one fails, the other is used alone, and the log says why the first was left out.

**Coinstore** (`coinstore:SYMBOL`) is read from its public order book, as described above.

**Pixa Markets** (`pixamarkets:WPIXA:SWAP.HIVE`) is the WPIXA / SWAP.HIVE pool on Hive Engine, as [Pixa Markets](https://pixa.markets) reports it in `/api/pools`. WPIXA is PIXA wrapped on Hive Engine, so it counts as one PIXA only while the bridge (`/api/bridge`) reports it open and covered by native PIXA reserves. A closed or uncovered bridge, a failed Hive Engine reading, or a reading more than 15 minutes old leaves the market out of the round.

A pool has no order book, so its fair value is read from its trades:

1. **The day's VWAP**, the SWAP.HIVE exchanged over the WPIXA traded in the last 24 hours, when the day is complete and at least `--impact-size` PIXA traded. A single small swap cannot set it.
2. **Otherwise the pool's spot price**, its SWAP.HIVE reserve over its WPIXA reserve. Moving it takes real capital against the reserves, and arbitrage brings it back.

SWAP.HIVE is redeemable one for one for HIVE. HIVE is valued at Hive's median price in HBD (`condenser_api.get_current_median_history_price`, from the first `--hive-rpc` node that answers), counting one HBD as one USD as Hive does. The result is a PIXA price in USD, converted to the Big Mac's currency like any other.

If no market gives a fair value, nothing is published for that round, and the chain keeps the witness's previous feed. `--token-price` can set a placeholder for the time before a listing. It is off by default.

## What it does

The feeder picks the Big Mac:

1. `--bigmac-price`, if set (a price you observe yourself, e.g. `"7.30 CHF"`);
2. otherwise the country of `--country`, if set;
3. otherwise the country or territory of the server's public IP, looked up via [ipinfo.io](https://ipinfo.io), then [ipwho.is](https://ipwho.is) and [country.is](https://country.is) if the one before does not answer.

For that country it uses its row in `latest.csv`, or, if it has none, an estimate (below). If the server's country cannot be told, the round fails with a message saying so, nothing is published, and the chain keeps the witness's previous feed. `--country=EUZ` asks for the euro area as a whole: the median of the euro area countries that have a row.

### Countries and territories without a row

The feed runs in any country or territory, in its own currency. For one with no row in `latest.csv`, it estimates the Big Mac price from its neighbours:

1. **The currency** is the one ISO 4217 assigns to the territory: XOF in Senegal, DKK in Greenland, USD in Puerto Rico, EUR in Montenegro.
2. **The neighbours** are the countries with a row in its [UN M49](https://unstats.un.org/unsd/methodology/m49/) sub-region (Western Africa, Southern Europe, …). With fewer than three there, the search widens to the intermediate region (Latin America and the Caribbean, Sub-Saharan Africa), then the continent, then the world.
3. **The estimate** is the median of the neighbours' prices, each converted into the territory's currency at today's rate. A neighbour whose currency has no rate is left out, but three must remain. If there is no rate into the territory's own currency (North Korea's KPW), the estimate is in USD: the feed is a ratio, so this does not change it.

The estimate is computed once a day and logged as one, for example `Big Mac in ME (estimate: median of ES, GR, HR, IT, PT, SI in Southern Europe) = 5.225 EUR`, or `median of 70 countries in the world` when the region is wider than eight. It never goes into `latest.csv`: a reported price replaces it as soon as its row is published, so [report yours](#reporting-a-price). `--estimate=false` turns it off, and a country without a row then fails the round as in v1.4.0 and v1.5.0.

Then every hour it:

1. reads that country's pick-up price and currency from [`latest.csv`](latest.csv) on the `main` branch of this repository. If the file cannot be fetched, the feed uses the last copy it fetched, and before any fetch succeeded, the copy built into the binary;
2. reads the PIXA fair value from each market (`coinstore:PIXAUSDT` and `pixamarkets:WPIXA:SWAP.HIVE` by default);
3. converts it into the Big Mac's currency if needed;
4. publishes `1.000 PXS = <Big Mac price / PIXA fair value> PIXA` for each witness.

Every round logs the full derivation, for example:

```
Big Mac in DE = 6.99 EUR (pick-up price as of 2026-10-24) | PIXA = 0.145 USDT [coinstore PIXAUSDT: bid 0.1339 / ask 0.145, 1000-PIXA impact 0.1339 / 0.551543] = 0.131914 EUR | FX USD→EUR 0.90975 (ECB 2026-11-19) → 1 PXS = 52.989 PIXA
```

Every network request times out after 60 s. A failed round is logged and retried at the next interval.

## Run

```bash
docker run -d --name bigmac-feed --restart unless-stopped \
  -e WITNESS_WIF=<active key> \
  pixarex/bigmac-feed:v1.6.0 \
  --witness=<witness name>
```

Add `--country=DE` (or any other country code) to use a fixed country instead of the detected one, or `--bigmac-price="7.80 CHF"` to use the price you pay.

To see what would be published without broadcasting (no key needed):

```bash
docker run --rm pixarex/bigmac-feed:v1.6.0 --dry-run --once --witness=<witness name>
```

It shows the detected country, its Big Mac price (and whether that is an estimate), and which markets answered.

## Options

| Flag | Default | Meaning |
|---|---|---|
| `--witness` | `initminer` | Witness account(s), comma-separated |
| `--wif` | `WITNESS_WIF` env | Active key(s), in the same order as `--witness` |
| `--rpc` | `https://api.pixagram.com` | Node to broadcast through |
| `--chain-id` | read from `--rpc` | Chain ID in hex |
| `--country` | detected from IP | Country whose Big Mac price to use: ISO 3166 code (`CN`, `CHN`), or `EUZ` for the median of the euro area countries in the price file |
| `--bigmac-price` | | Pick-up price of a Big Mac with its currency, e.g. `"7.30 CHF"`; overrides `--country` and the price file |
| `--estimate` | `true` | For a country or territory with no row, estimate the price from its region (see above); `false` fails the round instead |
| `--bigmac-url` | `latest.csv` on this repository's `main` | Price file; empty uses only the copy built into the binary |
| `--pair` | `coinstore:PIXAUSDT,pixamarkets:WPIXA:SWAP.HIVE` | PIXA market(s), repeatable or comma-separated: `coinstore:SYMBOL`, `coinstore:SYMBOL:QUOTE` when the quote currency cannot be read from the symbol, or `pixamarkets:WPIXA:SWAP.HIVE` |
| `--pixa-markets-url` | `https://pixa.markets` | Pixa Markets base URL, for the `pixamarkets` market |
| `--hive-rpc` | `https://api.hive.blog,https://api.openhive.network,https://api.deathwing.me` | Hive nodes, tried in order, for Hive's median HIVE price |
| `--impact-size` | `1000` | Order size in PIXA used to read the fair value; `0` = mid of the best bid and ask. On Pixa Markets, the least PIXA traded in 24 hours for the VWAP to be used |
| `--max-spread` | `0.25` | Widest spread, relative to the mid, at which a book has a fair value; `0` disables |
| `--token-price` | `0` (off) | Placeholder PIXA price, used only when no market gives a fair value |
| `--token-currency` | `USD` | Currency of `--token-price` |
| `--fx-url` | `https://api.frankfurter.dev/v1` | ECB rates; empty disables |
| `--fx-fallback-url` | `https://open.er-api.com/v6` | Rates for currencies the ECB does not cover; empty disables |
| `--fx-max-age` | `96h` | How long a cached FX rate may be reused while both FX sources are down |
| `--interval` | `1h` | How often to publish |
| `--once` | `false` | Publish once and exit |
| `--dry-run` | `false` | Compute and log the feed without broadcasting; no key needed |

## Changes in v1.6.0

- Every country and territory gets a Big Mac price in its own currency. One without a row in `latest.csv` is estimated as the median of its region's rows, converted at today's rate; before, the round failed and the witness had to set `--bigmac-price`. `--estimate=false` keeps the old behaviour.
- The server's country is also looked up on ipwho.is and country.is when ipinfo.io does not answer.

## Changes in v1.5.0

- PIXA is also valued on the Pixa Markets WPIXA / SWAP.HIVE pool, and the default `--pair` reads both Coinstore and Pixa Markets. With both answering the feed uses their average; with one down, the other alone. To keep the old behaviour, pass `--pair=coinstore:PIXAUSDT`.
- `--pixa-markets-url` and `--hive-rpc`.

## Changes in v1.4.0

- The Big Mac price comes from Pixa's own file, `latest.csv`, not from The Economist's index. It holds the pick-up price per country; delivery-app prices are kept apart in `delivery.csv` and are not used by the feed. Countries nobody has read yet start from The Economist's July 2026 edition.
- Every euro area country has its own row. `--country=EUZ` still works and gives the median of the euro area rows.
- A country without a row no longer falls back to the US price, and a server whose country cannot be detected no longer counts as being in the US. The round fails instead, and the message says to set `--bigmac-price` or `--country`.
- If `latest.csv` cannot be fetched, the feed keeps publishing from the last copy it fetched, or from the copy built into the binary.
- `--bigmac-url` now points at a price file in the format above. A URL of The Economist's CSV is rejected.

## Changes in v1.3.0

- PIXA is valued at the order book's fair value, not at the last trade.
- The Big Mac is priced in its local currency (`local_price`), not converted to USD at the survey's exchange rate (`dollar_price`). PIXA is converted into that currency at today's rate instead.
- `--pair` selects the market(s), in any quote currency; `--bigmac-price` lets a witness declare the price it pays.
- `--token-price` is now off by default and only applies when no market gives a fair value. Previously it defaulted to 0.12 USD and was used whenever the pair had not traded.
- `--dry-run`.

## Build

```bash
docker build -t bigmac-feed .
go test ./...
```

Publishing a GitHub release tagged `vX.Y.Z` builds the image, dry-runs it against the live markets and pushes `pixarex/bigmac-feed:vX.Y.Z`, moving `latest` to it ([`.github/workflows/docker-image.yml`](.github/workflows/docker-image.yml)). It needs the secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`.

`latest.csv` is built into the binary, so a new price reaches witnesses in two ways: at once through the published file, and with the next release as the built-in copy.

`chain.go` holds the transaction building, signing and broadcast; `bigmac.go` the price file and the Big Mac price; `estimate.go` the estimate for a country without a row; `market.go` the order book and fair value; `pixamarkets.go` the Pixa Markets pool; `fx.go` the currency conversion; `feed.go` the ratio; `main.go` wires them.
