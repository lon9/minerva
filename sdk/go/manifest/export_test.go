package manifest

// TopoSortForTest exposes the sorter so cycles can be tested directly: no
// manifest kind can form one through refs today.
func TopoSortForTest(deps [][]int) ([]int, error) { return topoSort(deps) }
