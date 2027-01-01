package routing

import (
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	reasonPending = "Pending"
	reasonIssued  = "Issued"
)

// certificateReady reads cert-manager's Ready condition off a Certificate.
// reason and message describe why it is not ready (cert-manager's own words
// when it gave any).
func certificateReady(cert *unstructured.Unstructured) (ready bool, reason, message string) {
	conds, _, _ := unstructured.NestedSlice(cert.Object, "status", "conditions")
	for _, raw := range conds {
		c, ok := raw.(map[string]any)
		if !ok || c["type"] != "Ready" {
			continue
		}
		reason, _ = c["reason"].(string)
		message, _ = c["message"].(string)
		// A condition cert-manager computed for an older spec (say, before the
		// issuer changed) says nothing about the current one. Servers that do not
		// report observedGeneration are taken at their word.
		if observed, _ := c["observedGeneration"].(int64); observed != 0 && observed < cert.GetGeneration() {
			return false, reasonPending, "cert-manager has not reconciled the latest certificate spec yet"
		}
		if c["status"] == "True" {
			return true, reasonIssued, "the certificate has been issued"
		}
		if reason == "" {
			reason = reasonPending
		}
		return false, reason, message
	}
	return false, reasonPending, "cert-manager has not reported on the certificate yet"
}

// certificateTimes is the validity window cert-manager reports, or nil before
// the first issuance.
func certificateTimes(cert *unstructured.Unstructured) *paasv1beta1.CustomDomainCertificate {
	notBefore, okB := parseTime(cert, "notBefore")
	notAfter, okA := parseTime(cert, "notAfter")
	if !okA && !okB {
		return nil
	}
	out := &paasv1beta1.CustomDomainCertificate{}
	if okB {
		out.IssuedAt = &notBefore
	}
	if okA {
		out.NotAfter = &notAfter
	}
	return out
}

func parseTime(cert *unstructured.Unstructured, field string) (metav1.Time, bool) {
	raw, found, _ := unstructured.NestedString(cert.Object, "status", field)
	if !found {
		return metav1.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return metav1.Time{}, false
	}
	return metav1.NewTime(t), true
}
