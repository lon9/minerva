package observability

import (
	"github.com/valkey-io/valkey-go"
	"github.com/valkey-io/valkey-go/valkeyotel"
)

// NewValkeyClient wraps valkey.NewClient with valkeyotel's instrumentation
// (design doc 6章): OTel spans plus valkey_dial_*/valkey_command_* metrics,
// the same valkey.Client interface a raw valkey.NewClient would return.
func NewValkeyClient(opt valkey.ClientOption) (valkey.Client, error) {
	return valkeyotel.NewClient(opt)
}
