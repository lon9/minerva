package audit

import (
	"errors"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/pkg/pagetoken"
)

// errInvalidPageToken is returned for a page_token this server did not issue.
var errInvalidPageToken = errors.New("audit: invalid page_token")

// maxCursorMillis is the end of the year 2299 in Unix milliseconds, the upper
// bound of ClickHouse's DateTime64. A cursor past it cannot be a stored
// occurred_at.
const maxCursorMillis = 10_413_791_999_999

// encodeCursor turns a keyset position into the opaque page_token: the
// occurred_at in Unix milliseconds (the column's precision) and the event id.
// A nil cursor, the last page, encodes to the empty token.
func encodeCursor(c *auditchrepo.Cursor) string {
	if c == nil {
		return ""
	}
	return pagetoken.Encode(c.OccurredAt, c.ID)
}

// decodeCursor is the inverse of encodeCursor. The empty token means the first
// page and decodes to a nil cursor. Anything that is not exactly what
// encodeCursor produces, including an id that is not a ULID, is refused.
func decodeCursor(token string) (*auditchrepo.Cursor, error) {
	if token == "" {
		return nil, nil
	}
	occurredAt, id, err := pagetoken.Decode(token, maxCursorMillis)
	if err != nil {
		return nil, errInvalidPageToken
	}
	return &auditchrepo.Cursor{OccurredAt: occurredAt, ID: id}, nil
}
