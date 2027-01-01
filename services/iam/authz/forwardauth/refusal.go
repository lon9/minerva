package forwardauth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
)

// A refusal an MCP client can act on. Traefik passes the ForwardAuth response
// on to the client unchanged, so it has to be in the client's protocol.

// mcpRefusalMessage is what an MCP client is told when its token's scope does
// not reach the request, or the request is not an MCP tool at all.
const mcpRefusalMessage = "this MCP token may not call this operation: it reaches only MCP tools, " +
	"within the access chosen at consent. If a change is intended, sign in again and choose \"Read and change\". " +
	"Some operations, such as granting access, are never available to MCP clients: ask the user to do them with the minerva CLI or Web Console."

func writeMCPRefusal(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusForbidden, codes.PermissionDenied, "permission_denied", mcpRefusalMessage)
}

// writeClientRemoved refuses a client its User removed (ADR-0169).
func writeClientRemoved(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusForbidden, codes.PermissionDenied, "permission_denied",
		"the user removed this MCP client, which stops the agent. Stop working and do not retry. "+
			"Tell the user; they can sign in again if they want the work to go on.")
}

// writeCheckUnavailable refuses a call that cannot be decided.
func writeCheckUnavailable(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusServiceUnavailable, codes.Unavailable, "unavailable",
		"authorization is unavailable for now. Wait a few seconds, then call again.")
}

// writeRateLimited refuses a call over the MCP rate limit (ADR-0162), saying
// when to try again in whole seconds, rounded up.
func writeRateLimited(w http.ResponseWriter, r *http.Request, retryAfter time.Duration) {
	seconds := int64((retryAfter + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	writeError(w, r, http.StatusTooManyRequests, codes.ResourceExhausted, "resource_exhausted", fmt.Sprintf(
		"too many MCP calls for this user, from this client or all of their clients together. "+
			"Wait %d seconds, then call again; do not retry before that.", seconds))
}

// writeError answers a gRPC or gRPC-Web request with a trailers-only response,
// and anything else with a Connect error body. message must be printable ASCII
// without "%", which grpc-message carries as it is.
func writeError(w http.ResponseWriter, r *http.Request, httpStatus int, code codes.Code, connectCode, message string) {
	if contentType := r.Header.Get("Content-Type"); strings.HasPrefix(contentType, "application/grpc") {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Grpc-Status", strconv.Itoa(int(code)))
		w.Header().Set("Grpc-Message", message)
		w.WriteHeader(httpStatus)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(httpStatus)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": connectCode, "message": message})
}
