// Package money is exact money: integer minor units with a typed currency
// (TYPE). 19.99 USD is 1999 and 1 500 XOF is 1500. Never a float. Amounts in
// different currencies never combine, and arithmetic that would overflow fails
// instead of wrapping.
package money

import (
	"errors"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Currency is an ISO 4217 code this service handles.
type Currency string

const (
	XOF Currency = "XOF"
	XAF Currency = "XAF"
	GNF Currency = "GNF"
	NGN Currency = "NGN"
	GHS Currency = "GHS"
	KES Currency = "KES"
	MAD Currency = "MAD"
	USD Currency = "USD"
	EUR Currency = "EUR"
	GBP Currency = "GBP"
)

// minorDigits are the digits of each currency's minor unit (DATA).
var minorDigits = map[Currency]int{
	XOF: 0, XAF: 0, GNF: 0,
	NGN: 2, GHS: 2, KES: 2, MAD: 2, USD: 2, EUR: 2, GBP: 2,
}

var (
	ErrUnsupportedCurrency = errors.New("currency is not supported")
	ErrInvalidAmount       = errors.New("amount must be exact decimal text with no more decimals than the currency allows")
	ErrAmountOutOfRange    = errors.New("amount is out of range")
	ErrCurrencyMismatch    = errors.New("amounts are in different currencies")
	ErrInvalidAllocation   = errors.New("allocation needs a non-negative amount and positive ratios")
)

// ParseCurrency reads a code; it refuses one this service does not handle.
func ParseCurrency(s string) (Currency, error) {
	c := Currency(s)
	if !c.Valid() {
		return "", ErrUnsupportedCurrency
	}
	return c, nil
}

// Valid reports whether this service handles the currency.
func (c Currency) Valid() bool { _, ok := minorDigits[c]; return ok }

// MinorDigits are the digits after the decimal point.
func (c Currency) MinorDigits() int { return minorDigits[c] }

func (c Currency) String() string { return string(c) }

// Money is an exact amount in minor units with its currency.
type Money struct {
	minor    int64
	currency Currency
}

var decimalAmount = regexp.MustCompile(`^(-?)(\d{1,19})(?:\.(\d{1,19}))?$`)

// New is an amount of minor units in the currency.
func New(minor int64, c Currency) (Money, error) {
	if !c.Valid() {
		return Money{}, ErrUnsupportedCurrency
	}
	return Money{minor, c}, nil
}

// Zero is no money in the currency.
func Zero(c Currency) Money { return Money{0, c} }

// Parse reads exact decimal text such as "19.99" or "1500". It refuses more
// decimal places than the currency has instead of rounding them away.
func Parse(amount, currency string) (Money, error) {
	c, err := ParseCurrency(currency)
	if err != nil {
		return Money{}, err
	}
	m := decimalAmount.FindStringSubmatch(amount)
	digits := c.MinorDigits()
	if m == nil || len(m[3]) > digits || (len(m[2]) > 1 && m[2][0] == '0') {
		return Money{}, ErrInvalidAmount
	}
	units, err := strconv.ParseInt(m[2]+m[3]+strings.Repeat("0", digits-len(m[3])), 10, 64)
	if err != nil {
		return Money{}, ErrAmountOutOfRange
	}
	if m[1] == "-" {
		units = -units
	}
	return Money{units, c}, nil
}

// Minor is the amount in minor units.
func (m Money) Minor() int64 { return m.minor }

// Currency is the amount's currency.
func (m Money) Currency() Currency { return m.currency }

func (m Money) IsZero() bool     { return m.minor == 0 }
func (m Money) IsNegative() bool { return m.minor < 0 }
func (m Money) IsPositive() bool { return m.minor > 0 }

// Valid reports whether the amount has a currency this service handles; the
// zero Money has none.
func (m Money) Valid() bool { return m.currency.Valid() }

// Equal reports whether both amounts and currencies are the same.
func (m Money) Equal(o Money) bool { return m == o }

// Add is m + o in the same currency.
func (m Money) Add(o Money) (Money, error) {
	if m.currency != o.currency {
		return Money{}, ErrCurrencyMismatch
	}
	if (o.minor > 0 && m.minor > math.MaxInt64-o.minor) || (o.minor < 0 && m.minor < math.MinInt64-o.minor) {
		return Money{}, ErrAmountOutOfRange
	}
	return Money{m.minor + o.minor, m.currency}, nil
}

// Sub is m - o in the same currency.
func (m Money) Sub(o Money) (Money, error) {
	if o.minor == math.MinInt64 {
		return Money{}, ErrAmountOutOfRange
	}
	return m.Add(Money{-o.minor, o.currency})
}

// Times is m multiplied by a whole factor.
func (m Money) Times(factor int64) (Money, error) {
	p := new(big.Int).Mul(big.NewInt(m.minor), big.NewInt(factor))
	if !p.IsInt64() {
		return Money{}, ErrAmountOutOfRange
	}
	return Money{p.Int64(), m.currency}, nil
}

// Allocate splits a non-negative amount by whole ratios without losing a
// minor unit: what integer division leaves over goes one unit at a time to the
// first shares.
func (m Money) Allocate(ratios ...int64) ([]Money, error) {
	total := new(big.Int)
	for _, r := range ratios {
		if r < 0 {
			return nil, ErrInvalidAllocation
		}
		total.Add(total, big.NewInt(r))
	}
	if len(ratios) == 0 || total.Sign() == 0 || m.minor < 0 {
		return nil, ErrInvalidAllocation
	}
	shares := make([]Money, len(ratios))
	left := m.minor
	for i, r := range ratios {
		s := new(big.Int).Mul(big.NewInt(m.minor), big.NewInt(r))
		s.Quo(s, total)
		shares[i] = Money{s.Int64(), m.currency}
		left -= s.Int64()
	}
	for i := 0; left > 0; i, left = i+1, left-1 {
		shares[i%len(shares)].minor++
	}
	return shares, nil
}

// Decimal is exact decimal text such as "19.99" or "1500", for contracts.
// Formatting for people belongs to the client.
func (m Money) Decimal() string {
	digits := m.currency.MinorDigits()
	u := new(big.Int).Abs(big.NewInt(m.minor)).String()
	if len(u) <= digits {
		u = strings.Repeat("0", digits-len(u)+1) + u
	}
	sign := ""
	if m.minor < 0 {
		sign = "-"
	}
	if digits == 0 {
		return sign + u
	}
	return sign + u[:len(u)-digits] + "." + u[len(u)-digits:]
}

func (m Money) String() string { return m.Decimal() + " " + string(m.currency) }
