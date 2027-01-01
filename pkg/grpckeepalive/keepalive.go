// Package grpckeepalive makes a gRPC client notice a peer that went away without closing the
// connection, such as one whose node lost its power.
package grpckeepalive

import (
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
)

const (
	// interval is above grpc-go servers' default 5m MinTime, or they GOAWAY.
	interval = 6 * time.Minute
	// Timeout is also what grpc-go sets as TCP_USER_TIMEOUT: a call the peer's kernel does not
	// acknowledge for this long closes the connection, whatever the interval. Without it the calls
	// wait for the kernel to give up, about 15 minutes.
	Timeout = 20 * time.Second
)

// DialOption is for every grpc.NewClient that dials another Pod.
func DialOption() grpc.DialOption {
	return grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: interval, Timeout: Timeout})
}
