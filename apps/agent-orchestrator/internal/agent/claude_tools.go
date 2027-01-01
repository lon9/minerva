package agent

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	toolServerName = "agent"
	// toolNamePrefix is what the program puts before the names of the server's tools.
	toolNamePrefix = "mcp__" + toolServerName + "__"
	// maxToolRequestBytes bounds one call. write_file carries a whole file.
	maxToolRequestBytes = 8 << 20
)

// toolServer offers the tools to the claude program over MCP, on the loopback address and only to
// who knows the run's password.
type toolServer struct {
	url           string
	authorization string
	http          *http.Server
}

// serveTools starts the server. The tools run in ctx, not in the context of the request, which
// knows neither the run's time limit nor its end.
func serveTools(ctx context.Context, session *claudeSession) (*toolServer, error) {
	server := mcp.NewServer(&mcp.Implementation{Name: toolServerName, Version: "1"}, nil)
	for _, tool := range session.tools.offered() {
		name := tool.Function.Name
		server.AddTool(&mcp.Tool{Name: name, Description: tool.Function.Description, InputSchema: tool.Function.Parameters},
			func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				text := session.call(ctx, name, string(request.Params.Arguments))
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
			})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true})

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for tool calls: %w", err)
	}
	s := &toolServer{
		url:           "http://" + listener.Addr().String() + "/mcp",
		authorization: "Bearer " + rand.Text(),
	}
	s.http = &http.Server{
		Handler:           s.authorized(http.MaxBytesHandler(handler, maxToolRequestBytes)),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() { _ = s.http.Serve(listener) }()
	return s, nil
}

func (s *toolServer) authorized(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(s.authorization)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *toolServer) close() {
	if err := s.http.Close(); err != nil {
		slog.Warn("close the tool server", "error", err)
	}
}
