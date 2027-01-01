package cmdutil

import (
	"context"
	"iter"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/sdk/go/function"
)

// ResolveFunction turns a Function name or id into its id.
func ResolveFunction(ctx context.Context, c *function.Client, project, environment, ref string) (string, error) {
	return ResolveRef("Function", ref,
		func() iter.Seq2[*functionv1.Function, error] { return c.ListFunctions(ctx, project, environment) },
		(*functionv1.Function).GetFunctionId, (*functionv1.Function).GetName)
}
