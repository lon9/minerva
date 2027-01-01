package storage

import (
	"errors"
	"testing"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func cell(name string, state paasv1beta1.StorageCellState, weight int32) paasv1beta1.StorageCell {
	c := paasv1beta1.StorageCell{}
	c.Name = name
	c.Spec.State = state
	c.Spec.Weight = weight
	return c
}

func TestAssignCell(t *testing.T) {
	active := paasv1beta1.StorageCellActive
	tests := []struct {
		name     string
		cells    []paasv1beta1.StorageCell
		assigned map[string]int
		want     string
		wantErr  error
	}{
		{"single active cell", []paasv1beta1.StorageCell{cell("default", active, 1)}, nil, "default", nil},
		{"least assigned per weight wins", []paasv1beta1.StorageCell{cell("a", active, 1), cell("b", active, 1)}, map[string]int{"a": 3, "b": 1}, "b", nil},
		{"weight scales capacity", []paasv1beta1.StorageCell{cell("a", active, 1), cell("b", active, 3)}, map[string]int{"a": 1, "b": 2}, "b", nil},
		{"tie goes to lowest name", []paasv1beta1.StorageCell{cell("b", active, 1), cell("a", active, 1)}, map[string]int{"a": 2, "b": 2}, "a", nil},
		{"read-only cell is skipped", []paasv1beta1.StorageCell{cell("a", paasv1beta1.StorageCellReadOnly, 1), cell("b", active, 1)}, map[string]int{"b": 9}, "b", nil},
		{"draining cell is skipped", []paasv1beta1.StorageCell{cell("a", paasv1beta1.StorageCellDraining, 1), cell("b", active, 1)}, nil, "b", nil},
		{"zero weight cell is skipped", []paasv1beta1.StorageCell{cell("a", active, 0), cell("b", active, 1)}, nil, "b", nil},
		{"no cells", nil, nil, "", ErrNoAssignableCell},
		{"no active cell", []paasv1beta1.StorageCell{cell("a", paasv1beta1.StorageCellReadOnly, 1)}, nil, "", ErrNoAssignableCell},
		{"only zero weight", []paasv1beta1.StorageCell{cell("a", active, 0)}, nil, "", ErrNoAssignableCell},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := AssignCell(tt.cells, tt.assigned)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("cell = %q, want %q", got, tt.want)
			}
		})
	}
}
