package main

import (
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// Order is the subset of an EVE market export row needed for pricing.
// PriceCents is an integer number of ISK cents; this avoids floating point
// rounding when applying EVE's tick rules.
type Order struct {
	PriceCents int64
	Bid        bool
	Jumps      int
	Volume     int64 // Remaining units; zero when the export has no volume column.
}

// MarketSummary contains the best eligible orders and the prices to copy for
// each side. A nil order means that side had no eligible orders.
type MarketSummary struct {
	BestBuy         *Order
	BestSell        *Order
	BuyCents        int64
	SellCents       int64
	BuyDepthCents   int64
	SellDepthCents  int64
	BuyDepthVolume  int64
	SellDepthVolume int64
	HasBuyDepth     bool
	HasSellDepth    bool
}

type marketCSVReadError struct{ error }

func (e *marketCSVReadError) Unwrap() error { return e.error }

type marketCSVSource struct {
	io.Reader
	err error
}

func (r *marketCSVSource) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if r.err == nil && err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return n, err
}

// ParseMarketCSV parses an EVE market export. Columns are located by header
// name, so additional columns and changes in column order are harmless.
func ParseMarketCSV(r io.Reader) ([]Order, error) {
	source := &marketCSVSource{Reader: r}
	cr := csv.NewReader(source)
	cr.FieldsPerRecord = -1 // EVE exports have a trailing empty column.
	read := func() ([]string, error) {
		record, err := cr.Read()
		// CSV parsing can mask a read failure or leave it buffered.
		if source.err != nil {
			return nil, &marketCSVReadError{source.err}
		}
		return record, err
	}
	header, err := read()
	if err != nil {
		return nil, fmt.Errorf("read market export header: %w", err)
	}
	indexes := make(map[string]int, len(header))
	for i, h := range header {
		indexes[strings.ToLower(strings.TrimSpace(h))] = i
	}
	priceAt, pok := indexes["price"]
	bidAt, bok := indexes["bid"]
	jumpsAt, jok := indexes["jumps"]
	if !pok || !bok || !jok {
		return nil, errors.New("market export must contain price, bid, and jumps columns")
	}
	volumeAt, vok := indexes["volremaining"]
	maxAt := priceAt
	if bidAt > maxAt {
		maxAt = bidAt
	}
	if jumpsAt > maxAt {
		maxAt = jumpsAt
	}
	var orders []Order
	for row := 2; ; row++ {
		rec, err := read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read market export row %d: %w", row, err)
		}
		if len(rec) <= maxAt {
			return nil, fmt.Errorf("market export row %d is missing required fields", row)
		}
		price, err := parseCents(rec[priceAt])
		if err != nil {
			return nil, fmt.Errorf("row %d price: %w", row, err)
		}
		bid, err := parseBool(rec[bidAt])
		if err != nil {
			return nil, fmt.Errorf("row %d bid: %w", row, err)
		}
		jumps, err := strconv.Atoi(strings.TrimSpace(rec[jumpsAt]))
		if err != nil || jumps < 0 {
			return nil, fmt.Errorf("row %d jumps is not a nonnegative integer", row)
		}
		var volume int64
		if vok {
			if len(rec) <= volumeAt {
				return nil, fmt.Errorf("market export row %d is missing volRemaining", row)
			}
			volume, err = parseUnits(rec[volumeAt])
			if err != nil {
				return nil, fmt.Errorf("row %d volRemaining: %w", row, err)
			}
		}
		orders = append(orders, Order{PriceCents: price, Bid: bid, Jumps: jumps, Volume: volume})
	}
	return orders, nil
}

func parseUnits(s string) (int64, error) {
	whole, frac, decimal := strings.Cut(strings.TrimSpace(s), ".")
	units, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || strings.HasPrefix(whole, "-") || decimal && (frac == "" || strings.Trim(frac, "0") != "") {
		return 0, fmt.Errorf("volume must be a nonnegative whole number (got %q)", s)
	}
	return units, nil
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q", s)
	}
}

// parseCents parses a positive decimal ISK amount exactly. More than two
// fractional digits are accepted only when the extra digits are zero.
func parseCents(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "-") {
		return 0, errors.New("price must be a positive decimal")
	}
	parts := strings.Split(s, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, fmt.Errorf("invalid decimal %q", s)
	}
	whole := new(big.Int)
	if _, ok := whole.SetString(parts[0], 10); !ok {
		return 0, fmt.Errorf("invalid decimal %q", s)
	}
	frac := ""
	if len(parts) == 2 {
		frac = parts[1]
	}
	for _, c := range frac {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("invalid decimal %q", s)
		}
	}
	if len(frac) > 2 && strings.Trim(frac[2:], "0") != "" {
		return 0, fmt.Errorf("price has more than two decimal places")
	}
	for len(frac) < 2 {
		frac += "0"
	}
	minor := new(big.Int)
	if frac != "" {
		if _, ok := minor.SetString(frac[:2], 10); !ok {
			return 0, fmt.Errorf("invalid decimal %q", s)
		}
	}
	whole.Mul(whole, big.NewInt(100)).Add(whole, minor)
	if !whole.IsInt64() {
		return 0, errors.New("price is too large")
	}
	price := whole.Int64()
	if price == 0 {
		return 0, errors.New("price must be a positive decimal")
	}
	if RaiseTick(price) == 0 {
		return 0, errors.New("price is too large to raise")
	}
	return price, nil
}

// DepthPrice returns the weighted price of the best 5% and the full filtered volume.
// Orders below 10% of the best buy or above 10 times the best sell are ignored
// so one lowball or scam order cannot dominate the average.
func DepthPrice(orders []Order, maxJumps int, bid bool) (cents, volume int64, ok bool) {
	var eligible []Order
	var best int64
	for _, o := range orders {
		if o.Bid != bid || o.Jumps > maxJumps || o.Volume <= 0 {
			continue
		}
		eligible = append(eligible, o)
		if bid {
			best = max(best, o.PriceCents)
		} else if best == 0 || o.PriceCents < best {
			best = o.PriceCents
		}
	}
	minBuy := best / 10
	if best%10 != 0 {
		minBuy++
	}
	keep := eligible[:0]
	for _, o := range eligible {
		if bid {
			if o.PriceCents < minBuy {
				continue
			}
		} else if best <= math.MaxInt64/10 && o.PriceCents > best*10 {
			continue
		}
		keep = append(keep, o)
		if volume > math.MaxInt64-o.Volume {
			return 0, 0, false
		}
		volume += o.Volume
	}
	if volume == 0 {
		return 0, 0, false
	}
	target := volume / 20
	if volume%20 != 0 {
		target++
	}
	slices.SortFunc(keep, func(a, b Order) int {
		if bid {
			return cmp.Compare(b.PriceCents, a.PriceCents)
		}
		return cmp.Compare(a.PriceCents, b.PriceCents)
	})
	var units int64
	var cost float64
	for _, o := range keep {
		take := min(o.Volume, target-units)
		cost += float64(o.PriceCents) * float64(take)
		units += take
		if units == target {
			break
		}
	}
	average := math.Round(cost / float64(units))
	if average >= float64(math.MaxInt64) {
		return math.MaxInt64, volume, true
	}
	return max(1, int64(average)), volume, true
}

// AnalyzeMarket selects the best eligible orders and calculates depth prices.
// The jump limit is inclusive.
func AnalyzeMarket(orders []Order, maxJumps int) MarketSummary {
	var out MarketSummary
	for i := range orders {
		o := orders[i]
		if o.Jumps > maxJumps {
			continue
		}
		if o.Bid {
			if out.BestBuy == nil || o.PriceCents > out.BestBuy.PriceCents {
				x := o
				out.BestBuy = &x
			}
		} else if out.BestSell == nil || o.PriceCents < out.BestSell.PriceCents {
			x := o
			out.BestSell = &x
		}
	}
	if out.BestBuy != nil {
		out.BuyCents = RaiseTick(out.BestBuy.PriceCents)
	}
	if out.BestSell != nil {
		out.SellCents = LowerTick(out.BestSell.PriceCents)
	}
	if cents, volume, ok := DepthPrice(orders, maxJumps, true); ok {
		out.BuyDepthCents, out.BuyDepthVolume = RaiseTick(cents), volume
		out.HasBuyDepth = out.BuyDepthCents != 0
	}
	if cents, volume, ok := DepthPrice(orders, maxJumps, false); ok {
		out.SellDepthCents, out.SellDepthVolume = LowerTick(cents), volume
		out.HasSellDepth = out.SellDepthCents != 0
	}
	return out
}

// RaiseTick returns the nearest valid price strictly above p, or zero if it cannot fit in int64.
func RaiseTick(p int64) int64 {
	t := tickForRaise(p)
	base := p - p%t
	if base > math.MaxInt64-t {
		return 0
	}
	return base + t
}

// LowerTick returns the nearest valid price strictly below p. At an exact
// power of ten, the lower side uses the finer tick of the lower price band.
func LowerTick(p int64) int64 {
	if p <= 1 {
		return 1
	} // prices are represented in cents; 0.01 is the floor.
	p--
	return p - p%tickForRaise(p)
}

func tickForRaise(p int64) int64 {
	if p < 1 {
		return 1
	}
	t := int64(1)
	// Prices are cents. At 100 ISK (10,000 cents) the four-significant-
	// figure tick becomes 0.10 ISK (10 cents), then grows by ten each decade.
	for p >= 10000 {
		p /= 10
		t *= 10
	}
	return t
}

func orderBrokerFee(value, rate float64) float64 {
	return math.Max(10_000, value*rate)
}

func buyOrderCost(value float64, buyBroker float64, location string) float64 {
	if location == "structure" {
		return value + orderBrokerFee(value, math.Max(0, buyBroker-.005)) + value*.005
	}
	return value + orderBrokerFee(value, buyBroker)
}

func sellOrderProceeds(value, broker, tax float64) float64 {
	return value - orderBrokerFee(value, broker) - value*tax
}

// CalculateMargin estimates percentage margin for a single-unit order, or -Inf if proceeds are nonpositive.
func CalculateMargin(buyCents, sellCents int64, buyBroker, brokerFee, salesTax float64, location string) float64 {
	if buyCents <= 0 || sellCents <= 0 {
		return 0
	}
	proceeds := math.Round(sellOrderProceeds(float64(sellCents), brokerFee, salesTax))
	if proceeds <= 0 {
		return math.Inf(-1)
	}
	cost := math.Round(buyOrderCost(float64(buyCents), buyBroker, location))
	return 100 * (1 - cost/proceeds)
}

// FormatCents formats an integer ISK amount with exactly two decimal places.
func FormatCents(cents int64) string {
	if cents < 0 {
		return fmt.Sprintf("-%d.%02d", -(cents / 100), -(cents % 100))
	}
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

// FormatDisplayCents adds readable thousands separators for terminal output.
// Clipboard values should continue to use FormatCents so they remain directly
// usable in EVE's price fields.
func FormatDisplayCents(cents int64) string {
	raw := FormatCents(cents)
	sign := ""
	if strings.HasPrefix(raw, "-") {
		sign, raw = "-", raw[1:]
	}
	parts := strings.SplitN(raw, ".", 2)
	whole := parts[0]
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + " " + whole[i:]
	}
	return sign + whole + "." + parts[1]
}

func FormatDisplayUnits(units int64) string {
	sign := ""
	if units < 0 {
		sign, units = "-", -units
	}
	whole := fmt.Sprintf("%d", units)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + " " + whole[i:]
	}
	return sign + whole
}
