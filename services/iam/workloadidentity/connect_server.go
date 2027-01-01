package workloadidentity

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
)

// tokenExchanger is the subset of *ExchangeService the Connect handler needs.
type tokenExchanger interface {
	Exchange(ctx context.Context, projectedToken string) (AccessToken, error)
}

// ConnectServer implements iamv1connect.IamWorkloadIdentityServiceHandler.
// It is reachable without a Bearer token (the projected token in the body is
// the credential), so it never echoes why an exchange was refused.
type ConnectServer struct {
	exchanger tokenExchanger
	logger    *slog.Logger
}

var _ iamv1connect.IamWorkloadIdentityServiceHandler = (*ConnectServer)(nil)

func NewConnectServer(exchanger tokenExchanger) *ConnectServer {
	return &ConnectServer{exchanger: exchanger, logger: slog.Default()}
}

func (s *ConnectServer) ExchangeWorkloadIdentityToken(ctx context.Context, req *iamv1.ExchangeWorkloadIdentityTokenRequest) (*iamv1.ExchangeWorkloadIdentityTokenResponse, error) {
	if req.GetProjectedToken() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "projected_token is required")
	}

	token, err := s.exchanger.Exchange(ctx, req.GetProjectedToken())
	if errors.Is(err, ErrUnauthenticated) {
		s.logger.InfoContext(ctx, "workload identity exchange refused", "reason", err)
		return nil, connect.NewError(connect.CodeUnauthenticated, "unauthenticated")
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "workload identity exchange failed upstream", "error", err)
		return nil, connect.NewError(connect.CodeUnavailable, "token exchange temporarily unavailable")
	}

	return &iamv1.ExchangeWorkloadIdentityTokenResponse{
		AccessToken:      token.Value,
		ExpiresInSeconds: token.ExpiresInSeconds,
	}, nil
}
