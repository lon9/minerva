package admin

import (
	"fmt"
	"strconv"

	"github.com/lon9/minerva/pkg/apipage"
)

// clampPageSize applies AIP-158's page_size fallback/clamp policy, shared by
// every List RPC in this package: an unspecified or non-positive page_size
// (proto3 int32 default 0) falls back to def, and an oversized one is capped
// at max rather than rejected or served unbounded.
func clampPageSize(pageSize, def, max int) int {
	return apipage.Clamp(pageSize, def, max)
}

// encodeOffsetPageToken/decodeOffsetPageToken implement page_token as a
// plain integer offset. They back List RPCs whose underlying repository
// call has no keyset pagination of its own (currently only
// GroupMembershipService.ListMembers - group membership lists are not
// expected to grow large enough to need real keyset pagination, YAGNI). An
// empty token decodes to offset 0 (the first page).
func encodeOffsetPageToken(offset int) string {
	return strconv.Itoa(offset)
}

func decodeOffsetPageToken(token string) (int, error) {
	if token == "" {
		return 0, nil
	}
	offset, err := strconv.Atoi(token)
	if err != nil || offset < 0 {
		return 0, fmt.Errorf("admin: malformed page_token %q", token)
	}
	return offset, nil
}
