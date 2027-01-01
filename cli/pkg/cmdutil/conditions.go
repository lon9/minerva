package cmdutil

import (
	"math"
	"strconv"
)

// quantityScale keeps six decimal places, far below any metered unit.
const quantityScale = 1e6

// RoundQuantity formats a metered quantity without floating-point noise
// (0.30000000000000004 -> 0.3).
func RoundQuantity(v float64) string {
	return strconv.FormatFloat(math.Round(v*quantityScale)/quantityScale, 'f', -1, 64)
}
