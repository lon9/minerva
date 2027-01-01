package notification

import (
	"errors"

	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/pagetoken"
)

// errInvalidPageToken is returned for a page_token this server did not issue.
var errInvalidPageToken = errors.New("notification: invalid page_token")

// encodeCursor turns a keyset position into the opaque page_token: the
// occurred_at in Unix milliseconds (timestamptz's practical precision here)
// and the event id. A nil cursor, the last page, encodes to the empty token
// (mirrors services/audit's page_token.go).
func encodeCursor(c *notificationrepo.Cursor) string {
	if c == nil {
		return ""
	}
	return pagetoken.Encode(c.OccurredAt, c.ID)
}

// decodeCursor is the inverse of encodeCursor. The empty token means the
// first page and decodes to a nil cursor. Anything that is not exactly what
// encodeCursor produces, including an id that is not a ULID, is refused.
func decodeCursor(token string) (*notificationrepo.Cursor, error) {
	if token == "" {
		return nil, nil
	}
	occurredAt, id, err := pagetoken.Decode(token, 0)
	if err != nil {
		return nil, errInvalidPageToken
	}
	return &notificationrepo.Cursor{OccurredAt: occurredAt, ID: id}, nil
}
