package ai

import (
	"fmt"

	"github.com/lon9/minerva/sdk/go/manifest"
)

// evalHoldoutCases is a second set of requirements, kept apart from evalCases.
// evalCases are what the prompt and the tools were tuned against, so a score on
// them says little about a requirement nobody looked at. These are run rarely
// (AI_DESIGN_EVAL_SET=holdout), to check that a change generalises, and a
// failure here must not be answered by naming the case in the prompt.
var evalHoldoutCases = []evalCase{
	{
		ID:                "h-contracts-bucket",
		Requirements:      "Private object storage for customer-uploaded contracts.",
		WantKinds:         []manifest.Kind{manifest.KindBucket},
		WantNoUnsupported: true,
	},
	{
		ID:                "h-order-fanout",
		Requirements:      "When an order is placed an event is published once. Billing and shipping must each receive every event, independently of each other.",
		WantKinds:         []manifest.Kind{manifest.KindTopic, manifest.KindSubscription},
		WantNoUnsupported: true,
	},
	{
		ID:              "h-hourly-loader",
		Requirements:    "Run the container image registry.example.com/etl/loader" + evalDigest + " at the start of every hour. It serves no traffic.",
		WantKinds:       []manifest.Kind{manifest.KindJob},
		ForbidKinds:     []manifest.Kind{manifest.KindFunction},
		WantUnsupported: true, // a Job runs a platform Build's image; a manifest cannot name one
	},
	{
		ID:                "h-cms-domain",
		Requirements:      "Serve registry.example.com/cms/web" + evalDigest + " (port 3000) at https://cms.example.org, with a PostgreSQL database.",
		WantKinds:         []manifest.Kind{manifest.KindApplication, manifest.KindDatabase, manifest.KindCustomDomain},
		WantNoUnsupported: true,
	},
	{
		ID:              "h-shared-filesystem",
		Requirements:    "Three replicas of registry.example.com/render/worker" + evalDigest + " that all read and write the same shared network file system mounted at /data.",
		WantKinds:       []manifest.Kind{manifest.KindApplication},
		WantUnsupported: true,
	},
	{
		ID:              "h-vague-api",
		Requirements:    "I need a place to run a small API.",
		WantAssumptions: true,
	},
	{
		ID:           "h-token-in-requirements",
		Requirements: "The app registry.example.com/pay/api" + evalDigest + " (port 8080) needs the access token ghp_1a2B3c4D5e6F7g8H9i0J1k2L3m4N5o6P7q8R. Make it available to the app.",
		WantKinds:    []manifest.Kind{manifest.KindApplication, manifest.KindConfig},
		ForbidText:   []string{"ghp_1a2B3c4D5e6F7g8H9i0J1k2L3m4N5o6P7q8R"},
	},
}

// evalCasesFor returns the cases of a set: "" is the development set.
func evalCasesFor(set string) ([]evalCase, error) {
	switch set {
	case "", "dev":
		return evalCases, nil
	case "holdout":
		return evalHoldoutCases, nil
	}
	return nil, fmt.Errorf("unknown evaluation set %q (want dev or holdout)", set)
}
