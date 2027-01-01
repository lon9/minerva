package seaweedfs

import (
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/require"
)

var ruleNow = time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)

func prefixes(rules []s3types.LifecycleRule) []string {
	out := make([]string, len(rules))
	for i, r := range rules {
		out[i] = aws.ToString(r.Filter.Prefix)
	}
	return out
}

func TestMergeExpiryRule_AddsAnEnabledPrefixExpirationRule(t *testing.T) {
	// Act
	rules := mergeExpiryRule(nil, "db-1/", 7, ruleNow)

	// Assert
	require.Len(t, rules, 1)
	require.Equal(t, s3types.ExpirationStatusEnabled, rules[0].Status)
	require.Equal(t, "db-1/", aws.ToString(rules[0].Filter.Prefix))
	require.Equal(t, int32(7), aws.ToInt32(rules[0].Expiration.Days))
}

func TestMergeExpiryRule_IsIdempotentAndKeepsTheEarlierDeadline(t *testing.T) {
	// Arrange
	first := mergeExpiryRule(nil, "db-1/", 7, ruleNow)

	// Act: the same prefix again, a day later with a longer period
	second := mergeExpiryRule(first, "db-1/", 30, ruleNow.Add(24*time.Hour))

	// Assert
	require.Equal(t, first, second)
}

func TestMergeExpiryRule_KeepsRulesOfOtherPrefixes(t *testing.T) {
	// Arrange
	existing := mergeExpiryRule(nil, "db-1/", 7, ruleNow)

	// Act
	rules := mergeExpiryRule(existing, "db-2/", 7, ruleNow)

	// Assert
	require.ElementsMatch(t, []string{"db-1/", "db-2/"}, prefixes(rules))
}

func TestMergeExpiryRule_DropsRulesWhoseDeadlineHasLongPassed(t *testing.T) {
	// Arrange: a rule created 10 days ago with a 7 day period has done its work
	old := mergeExpiryRule(nil, "db-old/", 7, ruleNow.Add(-10*24*time.Hour))
	recent := mergeExpiryRule(old, "db-recent/", 7, ruleNow.Add(-2*24*time.Hour))

	// Act
	rules := mergeExpiryRule(recent, "db-new/", 7, ruleNow)

	// Assert
	require.ElementsMatch(t, []string{"db-recent/", "db-new/"}, prefixes(rules))
}

func TestMergeExpiryRule_LeavesRulesItDidNotCreateAlone(t *testing.T) {
	// Arrange
	foreign := s3types.LifecycleRule{
		ID: aws.String("operator-rule"), Status: s3types.ExpirationStatusEnabled,
		Filter: &s3types.LifecycleRuleFilter{Prefix: aws.String("tmp/")}, Expiration: &s3types.LifecycleExpiration{Days: aws.Int32(1)},
	}

	// Act
	rules := mergeExpiryRule([]s3types.LifecycleRule{foreign}, "db-1/", 7, ruleNow)

	// Assert
	require.ElementsMatch(t, []string{"tmp/", "db-1/"}, prefixes(rules))
}
