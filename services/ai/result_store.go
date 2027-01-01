package ai

import (
	"context"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/lon9/minerva/pkg/valkeykey"
)

// ValkeyResultStore keeps run results under ai:run_result:<run id> (ADR-0158).
// It uses only GET and SET, which ai-admin's ACL user is limited to.
type ValkeyResultStore struct{ client valkey.Client }

var _ ResultStore = (*ValkeyResultStore)(nil)

// NewValkeyResultStore returns a store over client.
func NewValkeyResultStore(client valkey.Client) *ValkeyResultStore {
	return &ValkeyResultStore{client: client}
}

func resultKey(runID string) string { return valkeykey.AI.Key("run_result", runID) }

// Put keeps value for ttl.
func (s *ValkeyResultStore) Put(ctx context.Context, runID string, value []byte, ttl time.Duration) error {
	cmd := s.client.B().Set().Key(resultKey(runID)).Value(valkey.BinaryString(value)).Px(ttl).Build()
	return s.client.Do(ctx, cmd).Error()
}

// Get reports false when nothing is kept for runID.
func (s *ValkeyResultStore) Get(ctx context.Context, runID string) ([]byte, bool, error) {
	value, err := s.client.Do(ctx, s.client.B().Get().Key(resultKey(runID)).Build()).AsBytes()
	if valkey.IsValkeyNil(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return value, true, nil
}
