// Package kubeerr classifies errors the Kubernetes API server answers with.
package kubeerr

import apierrors "k8s.io/apimachinery/pkg/api/errors"

// Transient reports whether err is an answer of an API server that is struggling rather than
// refusing: an etcd timeout (answered as 500), a request timeout, throttling or unavailability.
// Repeating a read can succeed. Network errors and deadlines are not included, since
// connecterr.Internal already answers them as Unavailable.
//
// Use it for reads only: after a write, such an answer leaves open whether the write happened,
// and UNAVAILABLE invites a client to repeat it.
func Transient(err error) bool {
	return apierrors.IsInternalError(err) || apierrors.IsServerTimeout(err) || apierrors.IsTimeout(err) ||
		apierrors.IsServiceUnavailable(err) || apierrors.IsTooManyRequests(err)
}
