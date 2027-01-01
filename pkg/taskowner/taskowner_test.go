package taskowner_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/taskowner"
)

// fakeChecker answers each call with the next of errs, then nil.
type fakeChecker struct {
	errs  []error
	calls int
}

func (f *fakeChecker) CheckOpen(context.Context, string, string) error {
	f.calls++
	if len(f.errs) == 0 {
		return nil
	}
	err := f.errs[0]
	f.errs = f.errs[1:]
	return err
}

func TestCreate(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		taskID  string
		checker taskowner.Checker
		want    []string
		wantErr error
	}{
		{"without a task nothing is checked", "", nil, []string{"create"}, nil},
		{"an open task", "t1", &fakeChecker{}, []string{"create"}, nil},
		{"a closed task creates nothing", "t1", &fakeChecker{errs: []error{taskowner.ErrNotOpen}}, nil, taskowner.ErrNotOpen},
		{"a task closed meanwhile undoes it", "t1", &fakeChecker{errs: []error{nil, taskowner.ErrNotOpen}}, []string{"create", "undo"}, taskowner.ErrNotOpen},
		{"an unreachable project service undoes it", "t1", &fakeChecker{errs: []error{nil, boom}}, []string{"create", "undo"}, boom},
		{"a service without the check refuses", "t1", nil, nil, taskowner.ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var done []string

			got, err := taskowner.Create(context.Background(), tc.checker, "p1", tc.taskID,
				func() (string, error) { done = append(done, "create"); return "r1", nil },
				func(context.Context, string) error { done = append(done, "undo"); return nil })

			if !errors.Is(err, tc.wantErr) || !slices.Equal(done, tc.want) {
				t.Fatalf("done = %v, err = %v; want %v, %v", done, err, tc.want, tc.wantErr)
			}
			if err == nil && got != "r1" {
				t.Errorf("result = %q", got)
			}
		})
	}
}

func TestConnectError(t *testing.T) {
	for err, want := range map[error]connect.Code{
		taskowner.ErrNotOpen:     connect.CodeFailedPrecondition,
		taskowner.ErrUnavailable: connect.CodeFailedPrecondition,
	} {
		if got := connect.CodeOf(taskowner.ConnectError(err)); got != want {
			t.Errorf("%v: code = %v, want %v", err, got, want)
		}
	}
	if taskowner.ConnectError(errors.New("other")) != nil {
		t.Error("an unrelated error must be left to the service")
	}
}
