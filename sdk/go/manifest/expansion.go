package manifest

import (
	"errors"

	"gopkg.in/yaml.v3"
)

// maxExpandedBytes bounds what the documents of one Parse may hold once every
// alias is written out. An alias costs a few bytes in the file and the whole of
// its anchor afterwards, so the size of the file does not bound memory.
const maxExpandedBytes = 8 << 20

var (
	errExpansion = errors.New("the manifest is too large once its aliases are expanded")
	errSelfAlias = errors.New("an alias refers to a value that contains it")
)

type expansionBudget struct {
	left  int
	sizes map[*yaml.Node]int // 0 while the node is being measured
}

func newExpansionBudget() *expansionBudget {
	return &expansionBudget{left: maxExpandedBytes, sizes: map[*yaml.Node]int{}}
}

// spend takes the expanded size of a document off the budget.
func (b *expansionBudget) spend(n *yaml.Node) error {
	size, err := b.measure(n)
	if err != nil {
		return err
	}
	b.left -= size
	if b.left < 0 {
		return errExpansion
	}
	return nil
}

// measure is the expanded size of n: one per node plus the text of its scalars.
// It never returns more than maxExpandedBytes+1, so sums cannot overflow.
func (b *expansionBudget) measure(n *yaml.Node) (int, error) {
	if n.Kind == yaml.AliasNode {
		return b.measure(n.Alias)
	}
	if size, ok := b.sizes[n]; ok {
		if size == 0 {
			return 0, errSelfAlias
		}
		return size, nil
	}
	b.sizes[n] = 0
	size := 1 + len(n.Value)
	for _, child := range n.Content {
		s, err := b.measure(child)
		if err != nil {
			return 0, err
		}
		size = min(size+s, maxExpandedBytes+1)
	}
	b.sizes[n] = size
	return size, nil
}
