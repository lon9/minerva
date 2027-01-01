package seaweedfs

import (
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const (
	// expiryRuleIDPrefix marks the rules mergeExpiryRule owns. The creation date follows it,
	// so a later call can tell which rules have finished their work: S3 allows only 1000 rules
	// per bucket and every deleted resource adds one.
	expiryRuleIDPrefix = "minerva-expire:"
	expiryDateLayout   = "20060102"
	// expiryPruneSlackDays keeps a finished rule a little longer than its period, because the
	// lifecycle worker scans periodically rather than at the deadline.
	expiryPruneSlackDays = 2
)

// mergeExpiryRule returns rules with an expiration rule for prefix added. A prefix that already
// has one is left alone (the earlier deadline wins, so a repeated call never postpones the
// cleanup), rules this function created whose period and slack are over are dropped, and rules
// it did not create are kept untouched.
func mergeExpiryRule(rules []s3types.LifecycleRule, prefix string, days int32, now time.Time) []s3types.LifecycleRule {
	out := make([]s3types.LifecycleRule, 0, len(rules)+1)
	exists := false
	for _, r := range rules {
		if created, ours := expiryRuleCreated(r); ours {
			if expiryRuleFinished(r, created, now) {
				continue
			}
			if aws.ToString(r.Filter.Prefix) == prefix {
				exists = true
			}
		}
		out = append(out, r)
	}
	if exists {
		return out
	}
	return append(out, s3types.LifecycleRule{
		ID:         aws.String(expiryRuleIDPrefix + now.UTC().Format(expiryDateLayout) + ":" + prefix),
		Status:     s3types.ExpirationStatusEnabled,
		Filter:     &s3types.LifecycleRuleFilter{Prefix: aws.String(prefix)},
		Expiration: &s3types.LifecycleExpiration{Days: aws.Int32(days)},
	})
}

// expiryRuleCreated reads the creation date of a rule mergeExpiryRule made; ours is false for
// any other rule, including one that is malformed.
func expiryRuleCreated(r s3types.LifecycleRule) (created time.Time, ours bool) {
	id := aws.ToString(r.ID)
	rest, found := strings.CutPrefix(id, expiryRuleIDPrefix)
	if !found || r.Filter == nil || r.Expiration == nil || r.Expiration.Days == nil {
		return time.Time{}, false
	}
	date, _, found := strings.Cut(rest, ":")
	if !found {
		return time.Time{}, false
	}
	t, err := time.Parse(expiryDateLayout, date)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// hasExpiryRule reports whether rules already hold a rule mergeExpiryRule made for prefix and
// would not drop as finished.
func hasExpiryRule(rules []s3types.LifecycleRule, prefix string, now time.Time) bool {
	for _, r := range rules {
		if created, ours := expiryRuleCreated(r); ours && !expiryRuleFinished(r, created, now) && aws.ToString(r.Filter.Prefix) == prefix {
			return true
		}
	}
	return false
}

// expiryRuleFinished reports that a rule's period and slack are over.
func expiryRuleFinished(r s3types.LifecycleRule, created, now time.Time) bool {
	return now.After(created.AddDate(0, 0, int(aws.ToInt32(r.Expiration.Days))+expiryPruneSlackDays))
}
