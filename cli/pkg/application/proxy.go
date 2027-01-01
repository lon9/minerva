package application

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// headerProxyAuthorization carries the token to workload-auth. The Application's public route drops
// it in every auth mode, so the Application never receives it (ADR-0163).
const headerProxyAuthorization = "X-Minerva-Authorization"

type tokenFunc func(context.Context) (string, error)

func newProxyCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, connectAddress, caFile string
	var port int
	cmd := &cobra.Command{
		Use:   "proxy <name-or-id>",
		Short: "Open a signed-in-only Application in a browser through a local proxy",
		Long: "Listens on 127.0.0.1 and forwards to the Application's URL, adding your access token. " +
			"Nothing about the Application or your permissions changes, and the Application does not receive " +
			"the token. While it runs, any program on this computer can reach the Application as you. " +
			"Stop it with Ctrl-C.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()
			id, err := resolveApplication(cmd.Context(), client.Application, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			app, err := client.Application.GetApplication(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if err := proxyable(app); err != nil {
				return err
			}

			token, err := f.TokenSource()
			if err != nil {
				return err
			}
			transport, err := proxyTransport(connectAddress, caFile)
			if err != nil {
				return err
			}
			listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
			if err != nil {
				return fmt.Errorf("listen: %w", err)
			}
			hosts := proxyHosts(app.GetHostname(), listener.Addr().(*net.TCPAddr).Port)
			server := &http.Server{
				Handler:           newProxyHandler(&url.URL{Scheme: "https", Host: app.GetHostname()}, hosts, token, transport),
				ReadHeaderTimeout: 10 * time.Second,
			}
			stop := context.AfterFunc(cmd.Context(), func() { _ = server.Close() })
			defer stop()
			fmt.Fprintf(cmdutil.Notes(cmd), "http://%s -> https://%s\n", hosts[0], app.GetHostname())
			if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
				return fmt.Errorf("serve: %w", err)
			}
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&port, "port", 0, "local port (0 picks a free one)")
	cmd.Flags().StringVar(&connectAddress, "connect-address", "",
		"host:port to connect to instead of resolving the Application's hostname (local development)")
	cmd.Flags().StringVar(&caFile, "ca-cert", "", "PEM file of a CA to trust for the Application's certificate")
	return cmd
}

// proxyable reports why app has nothing for the proxy to do.
func proxyable(app *applicationv1.Application) error {
	switch {
	case app.GetKind() == applicationv1.ApplicationKind_APPLICATION_KIND_WORKER:
		return errors.New("a worker Application has no public URL")
	case app.GetHostname() == "":
		return errors.New("the Application has no hostname yet (not Ready, or it lost the hostname to an older Application)")
	case app.GetAccessAuth() == applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC:
		return fmt.Errorf("the Application is public and needs no proxy: open https://%s directly", app.GetHostname())
	}
	return nil
}

// proxyHosts are the Host values the proxy answers to; the first is the one to open. It is named
// after the Application so that browsers keep its cookies apart from other local servers'.
func proxyHosts(hostname string, port int) []string {
	label, _, _ := strings.Cut(hostname, ".")
	p := strconv.Itoa(port)
	return []string{
		net.JoinHostPort(label+".localhost", p),
		net.JoinHostPort("localhost", p),
		net.JoinHostPort("127.0.0.1", p),
	}
}

// fromOwnPage rejects what another web page could make the browser send: a rebound DNS name, a
// cross-origin request and a cross-site one.
func fromOwnPage(r *http.Request, hosts []string) bool {
	if !slices.Contains(hosts, r.Host) {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "none", "same-origin":
		return true
	}
	return false
}

func newProxyHandler(target *url.URL, hosts []string, token tokenFunc, transport http.RoundTripper) http.Handler {
	targetOrigin := target.Scheme + "://" + target.Host
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !fromOwnPage(r, hosts) {
			http.Error(w, "proxy: refused: open "+"http://"+hosts[0]+" directly, not from another site", http.StatusForbidden)
			return
		}
		accessToken, err := token(r.Context())
		if err != nil {
			http.Error(w, "proxy: no access token, run `minerva auth login`: "+err.Error(), http.StatusBadGateway)
			return
		}
		local := "http://" + r.Host
		proxy := &httputil.ReverseProxy{
			Transport: transport,
			Rewrite: func(p *httputil.ProxyRequest) {
				p.SetURL(target)
				p.Out.Header.Set(headerProxyAuthorization, "Bearer "+accessToken)
				if p.Out.Header.Get("Origin") != "" {
					p.Out.Header.Set("Origin", targetOrigin)
				}
			},
			ModifyResponse: func(res *http.Response) error {
				rewriteResponse(res.Header, targetOrigin, local)
				return nil
			},
		}
		proxy.ServeHTTP(w, r)
	})
}

// rewriteResponse keeps the browser on the proxy: redirects to the Application's own origin become
// local ones, and cookies lose the Domain the browser would reject on localhost.
func rewriteResponse(h http.Header, targetOrigin, local string) {
	if location := h.Get("Location"); location == targetOrigin || strings.HasPrefix(location, targetOrigin+"/") {
		h.Set("Location", local+strings.TrimPrefix(location, targetOrigin))
	}
	cookies := h.Values("Set-Cookie")
	if len(cookies) == 0 {
		return
	}
	h.Del("Set-Cookie")
	for _, cookie := range cookies {
		parts := slices.DeleteFunc(strings.Split(cookie, ";"), func(part string) bool {
			return strings.HasPrefix(strings.ToLower(strings.TrimSpace(part)), "domain=")
		})
		h.Add("Set-Cookie", strings.Join(parts, ";"))
	}
}

// proxyTransport is the default transport, optionally connecting to connectAddress whatever the
// hostname and trusting the CA in caFile as well as the system's.
func proxyTransport(connectAddress, caFile string) (*http.Transport, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if connectAddress != "" {
		transport.Proxy = nil
		transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, network, connectAddress)
		}
	}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read --ca-cert: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("--ca-cert %s holds no PEM certificate", caFile)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return transport, nil
}
