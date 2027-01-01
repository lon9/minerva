# minerva Go SDK

Go client for the minerva PaaS control plane. It wraps the gRPC API with credential resolution,
token refresh, paging and polling.

**Pre-release (v0.x): any release may contain breaking changes.** Pin a version.

```sh
go get github.com/lon9/minerva/sdk/go@latest
```

Requires Go 1.27.5 or later. The import path ends in `/go`, and the package name is `paas`.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	paas "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/sdk/go/auth"
)

func main() {
	ctx := context.Background()
	client, err := paas.NewClient(ctx,
		paas.WithEndpoint("https://gateway.example.com"),
		paas.WithTokenSource(&auth.Resolver{
			ServiceAccount: &auth.ServiceAccountConfig{
				ClientID:     os.Getenv("MINERVA_SERVICE_ACCOUNT_CLIENT_ID"),
				ClientSecret: os.Getenv("MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET"),
				TokenURL:     "https://auth.example.com/oauth2/token",
			},
		}),
	)
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	for project, err := range client.Project.ListProjects(ctx) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(project.GetName())
	}
}
```

Request and response types come from `github.com/lon9/minerva/proto/paas/<service>/v1`.
Behaviour shared with the other SDKs is described in
[sdk-common-behavior.md](../../docs/design/sdk-common-behavior.md).
