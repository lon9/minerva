package cmdutil

import "iter"

// Collect drains seq into a slice, stopping as soon as limit items have been
// gathered (design doc 7 章's "--limit フラグで打ち切れるように"). limit <= 0
// means no limit: every List* command built on an SDK iter.Seq2 pagination
// iterator (design doc 8.1 章) uses this so it never has to hand-roll the
// stop condition itself.
func Collect[T any](seq iter.Seq2[T, error], limit int) ([]T, error) {
	items := make([]T, 0)
	for item, err := range seq {
		if err != nil {
			return nil, err
		}
		items = append(items, item)
		if limit > 0 && len(items) >= limit {
			break
		}
	}
	return items, nil
}
