package function

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

const invokeTimeout = 5 * time.Minute

func newInvokeCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, scheme, method, path, data string
	var headers []string
	cmd := &cobra.Command{
		Use:   "invoke <name-or-id>",
		Short: "Call a Function's public URL with your access token",
		Long: "Sends one HTTP request to the Function's hostname. The access token of the active profile is sent as a " +
			"bearer token unless the Function's invocation auth is public. The response body is written to stdout; " +
			"a non-2xx status is reported as an error.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			id, err := resolveFunction(cmd.Context(), client.Function, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			fn, err := client.Function.GetFunction(cmd.Context(), project, environment, id)
			client.Close()
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if fn.Hostname == "" {
				return fmt.Errorf("function %s has no hostname yet (not Ready, or it lost the hostname to an older Function)", fn.FunctionId)
			}

			req, err := http.NewRequestWithContext(cmd.Context(), strings.ToUpper(method),
				scheme+"://"+fn.Hostname+"/"+strings.TrimPrefix(path, "/"), strings.NewReader(data))
			if err != nil {
				return fmt.Errorf("build request: %w", err)
			}
			for _, h := range headers {
				name, value, ok := strings.Cut(h, ":")
				if !ok || strings.TrimSpace(name) == "" {
					return fmt.Errorf("invalid --header %q: want 'Name: value'", h)
				}
				req.Header.Add(strings.TrimSpace(name), strings.TrimSpace(value))
			}
			if fn.GetSettings().GetInvocationAuth() != functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC {
				token, err := f.Token(cmd.Context())
				if err != nil {
					return err
				}
				req.Header.Set("Authorization", "Bearer "+token)
			}

			// Redirects are not followed so the bearer token is never replayed to another host.
			httpClient := &http.Client{
				Timeout:       invokeTimeout,
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			}
			resp, err := httpClient.Do(req)
			if err != nil {
				return fmt.Errorf("invoke %s: %w", fn.Hostname, err)
			}
			defer resp.Body.Close()
			if _, err := io.Copy(cmd.OutOrStdout(), resp.Body); err != nil {
				return fmt.Errorf("read response: %w", err)
			}
			if resp.StatusCode < 200 || resp.StatusCode > 299 {
				return fmt.Errorf("function responded with HTTP %s", resp.Status)
			}
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&scheme, "scheme", "https", "URL scheme (http only for local development)")
	cmd.Flags().StringVarP(&method, "method", "X", http.MethodGet, "HTTP method")
	cmd.Flags().StringVar(&path, "path", "/", "request path and query")
	cmd.Flags().StringVarP(&data, "data", "d", "", "request body")
	cmd.Flags().StringArrayVarP(&headers, "header", "H", nil, "extra request header 'Name: value' (repeatable)")
	return cmd
}
