package metering

import (
	"math/big"
)

// conversion turns a base-unit quantity into the unit people read. The server
// returns base units only (metering-service-design.md 6.1: "換算は表示側").
type conversion struct {
	divisor *big.Rat
	label   string
}

var (
	secondsPerHour = big.NewRat(3600, 1)
	bytesPerGiB    = new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), 30))
)

// conversions maps a base unit to its display conversion. A unit without an
// entry is shown as its base quantity only.
var conversions = map[string]conversion{
	"core_seconds": {divisor: secondsPerHour, label: "core-hours"},
	"byte_seconds": {divisor: new(big.Rat).Mul(bytesPerGiB, secondsPerHour), label: "GiB-hours"},
	"seconds":      {divisor: big.NewRat(60, 1), label: "minutes"},
}

// display renders quantity (a decimal string, which for byte_seconds can exceed
// float64's exact range, hence big.Rat) in the unit's display form. It returns
// "" when the unit has no conversion or the quantity does not parse.
func display(unit, quantity string) string {
	c, ok := conversions[unit]
	if !ok {
		return ""
	}
	q, ok := new(big.Rat).SetString(quantity)
	if !ok {
		return ""
	}
	return q.Quo(q, c.divisor).FloatString(3) + " " + c.label
}
