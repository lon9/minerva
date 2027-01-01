package storage

import (
	"errors"
	"sort"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// ErrNoAssignableCell means no StorageCell can take a new Bucket: none exists,
// none is Active, or every Active one has a non-positive weight.
var ErrNoAssignableCell = errors.New("storage: no assignable storage cell")

// AssignCell picks the cell a new Bucket goes to (ADR-0148). Only Active cells
// with a positive weight are candidates; the one with the lowest
// assigned/weight wins, ties going to the lowest name. assigned maps a cell
// name to the number of Buckets already placed there.
func AssignCell(cells []paasv1beta1.StorageCell, assigned map[string]int) (string, error) {
	candidates := make([]paasv1beta1.StorageCell, 0, len(cells))
	for _, c := range cells {
		if c.Spec.State == paasv1beta1.StorageCellActive && c.Spec.Weight > 0 {
			candidates = append(candidates, c)
		}
	}
	if len(candidates) == 0 {
		return "", ErrNoAssignableCell
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Name < candidates[j].Name })
	best := candidates[0]
	for _, c := range candidates[1:] {
		// assigned/weight compared by cross-multiplication to stay in integers;
		// strict < keeps the earlier (lower) name on a tie.
		if int64(assigned[c.Name])*int64(best.Spec.Weight) < int64(assigned[best.Name])*int64(c.Spec.Weight) {
			best = c
		}
	}
	return best.Name, nil
}
