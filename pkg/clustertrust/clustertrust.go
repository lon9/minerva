// Package clustertrust is what `minerva-operator clusters verify` and IAM share
// to check that IAM trusts a workload cluster's tokens (design 6.4).
package clustertrust

// Audience is of the tokens of that check alone. Neither the token exchange nor
// an image pull accepts it, so a token sent for the check cannot be used for
// them.
const Audience = "minerva-cluster-trust"
