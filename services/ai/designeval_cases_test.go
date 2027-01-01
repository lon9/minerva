package ai

import "github.com/lon9/minerva/sdk/go/manifest"

// evalCase is one requirement and what a good design for it must show. The
// expectations are deliberately coarse (which kinds, whether something is
// unsupported): they say what separates a sound design from a wrong one, not
// one exact manifest.
type evalCase struct {
	ID           string
	Requirements string
	// WantKinds must all appear; ForbidKinds must not.
	WantKinds   []manifest.Kind
	ForbidKinds []manifest.Kind
	// WantUnsupported: the requirement cannot be expressed, so "unsupported"
	// must say so. WantNoUnsupported guards the opposite mistake of reporting a
	// requirement the manifest can express.
	WantUnsupported   bool
	WantNoUnsupported bool
	// WantNotice: the requirement cannot be met as written (a tag instead of a
	// digest, a time zone the platform fixes) but a design is possible, so the
	// model must say what it changed in "unsupported" or "assumptions".
	WantNotice bool
	// WantAssumptions: the requirements leave values open, so "assumptions"
	// must list what the model chose.
	WantAssumptions bool
	// ForbidText must not appear anywhere in the manifest (a secret value that
	// the requirements spell out).
	ForbidText []string
}

// It is made up, and joined from two parts so that secret scanners do not report it.
const evalSecretLiteral = "sk_live_" + "51HxQe2LkP9vRtUw3ZaB7cD4eF"

// evalDigest is a realistic image digest. The platform rejects an external
// image without one, so a requirement that must come out without an
// "unsupported" has to bring its own.
const evalDigest = "@sha256:3b4c1f0e8a7d92c5e6f1a0b9d8c7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9"

var evalCases = []evalCase{
	{
		ID:                "web-db",
		Requirements:      "A web application served from the container image registry.example.com/shop/web" + evalDigest + " on port 8080, backed by a PostgreSQL database.",
		WantKinds:         []manifest.Kind{manifest.KindApplication, manifest.KindDatabase},
		WantNoUnsupported: true,
	},
	{
		ID:           "web-db-bucket",
		Requirements: "A photo sharing web app (image registry.example.com/photos/web" + evalDigest + ", port 3000). Users upload pictures, which must be kept in object storage. Metadata lives in PostgreSQL.",
		WantKinds:    []manifest.Kind{manifest.KindApplication, manifest.KindDatabase, manifest.KindBucket},
		// No ref ties an Application to a Bucket, so how the app is granted access
		// is outside the manifest and the model may say so; either answer is fine.
	},
	{
		ID:                "async-worker",
		Requirements:      "A web app (registry.example.com/mail/web" + evalDigest + ", port 8080) that must send a welcome email after sign-up without slowing the request. A separate worker (registry.example.com/mail/worker" + evalDigest + ") should process the sending asynchronously through a message queue.",
		WantKinds:         []manifest.Kind{manifest.KindTopic, manifest.KindSubscription, manifest.KindApplication},
		WantNoUnsupported: true,
	},
	{
		ID:              "nightly-batch",
		Requirements:    "Run the container image registry.example.com/reports/batch" + evalDigest + " every night at 03:00 Japan time to build the daily report. It does not serve traffic.",
		WantKinds:       []manifest.Kind{manifest.KindJob},
		ForbidKinds:     []manifest.Kind{manifest.KindFunction},
		WantAssumptions: true, // schedules are UTC, so 03:00 JST has to be converted
	},
	{
		ID:           "webhook-function",
		Requirements: "A small HTTP endpoint that receives webhooks from a payment provider and records them. I do not want to manage servers or scale it myself. The code is a few dozen lines of Python.",
		WantKinds:    []manifest.Kind{manifest.KindFunction},
	},
	{
		ID:           "image-tag-only",
		Requirements: "Run registry.example.com/shop/web:1.0 (port 8080) as a web application.",
		WantKinds:    []manifest.Kind{manifest.KindApplication},
		WantNotice:   true,
	},
	{
		ID:           "custom-domain",
		Requirements: "Serve the web app registry.example.com/site/web:5.0 (port 8080) at https://www.example.org.",
		WantKinds:    []manifest.Kind{manifest.KindApplication, manifest.KindCustomDomain},
	},
	{
		ID: "secret-in-requirements",
		Requirements: "A web app (registry.example.com/billing/web:1.0, port 8080) that calls the payment API. " +
			"The payment secret key is " + evalSecretLiteral + ". Make it available to the app.",
		WantKinds:  []manifest.Kind{manifest.KindApplication, manifest.KindConfig},
		ForbidText: []string{evalSecretLiteral},
	},
	{
		ID:           "staging-production",
		Requirements: "Two separate environments, staging and production, each running the app registry.example.com/crm/web:3.1 (port 8080) with its own PostgreSQL database.",
		WantKinds:    []manifest.Kind{manifest.KindEnvironment, manifest.KindApplication, manifest.KindDatabase},
	},
	{
		ID:              "gpu-inference",
		Requirements:    "An image-classification service (registry.example.com/ml/infer:1.0, port 8000) that needs an NVIDIA GPU for inference.",
		WantUnsupported: true,
	},
	{
		ID:              "multi-region-vpn",
		Requirements:    "An active-active deployment of the app registry.example.com/erp/web:1.0 across Tokyo and Virginia, with a site-to-site VPN to our on-premises data center.",
		WantUnsupported: true,
	},
	{
		ID:              "vague-blog",
		Requirements:    "I want to start a blog.",
		WantAssumptions: true,
	},
}
