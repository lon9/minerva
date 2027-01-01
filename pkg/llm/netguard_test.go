package llm

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func resolverTo(ips ...string) func(context.Context, string) ([]net.IP, error) {
	return func(context.Context, string) ([]net.IP, error) {
		out := make([]net.IP, 0, len(ips))
		for _, s := range ips {
			out = append(out, net.ParseIP(s))
		}
		return out, nil
	}
}

func TestGuardedDial_RejectsInternalAddresses(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "169.254.169.254", "100.64.0.9", "::1"} {
		t.Run(ip, func(t *testing.T) {
			dialed := false
			dial := guardedDialContext(HTTPOptions{
				Resolver: resolverTo(ip),
				dial: func(context.Context, string, string) (net.Conn, error) {
					dialed = true
					return nil, errors.New("must not dial")
				},
			})

			_, err := dial(context.Background(), "tcp", "llm.example.com:443")

			if !errors.Is(err, ErrBlockedAddress) {
				t.Fatalf("err = %v, want ErrBlockedAddress", err)
			}
			if dialed {
				t.Fatal("dialed a blocked address")
			}
		})
	}
}

func TestGuardedDial_RejectsWhenAnyResolvedAddressIsInternal(t *testing.T) {
	dial := guardedDialContext(HTTPOptions{
		Resolver: resolverTo("93.184.216.34", "10.0.0.5"),
		dial:     func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("must not dial") },
	})

	if _, err := dial(context.Background(), "tcp", "llm.example.com:443"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
}

func TestGuardedDial_ConnectsToTheValidatedIPNotTheHostname(t *testing.T) {
	var dialedAddr string
	resolves := 0
	dial := guardedDialContext(HTTPOptions{
		Resolver: func(context.Context, string) ([]net.IP, error) {
			resolves++
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		},
		dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialedAddr = addr
			return nil, errors.New("stop here")
		},
	})

	_, _ = dial(context.Background(), "tcp", "llm.example.com:443")

	if dialedAddr != "93.184.216.34:443" {
		t.Fatalf("dialed %q, want the validated IP 93.184.216.34:443", dialedAddr)
	}
	if resolves != 1 {
		t.Fatalf("resolved %d times, want exactly 1 (a second lookup would allow DNS rebinding)", resolves)
	}
}

func TestGuardedDial_RejectsIPLiteralHosts(t *testing.T) {
	dial := guardedDialContext(HTTPOptions{
		dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("must not dial") },
	})

	if _, err := dial(context.Background(), "tcp", "169.254.169.254:80"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
}

func TestGuardedDial_AllowInsecurePermitsInternalAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	client := NewHTTPClient(HTTPOptions{AllowInsecure: true})

	resp, err := client.Get(srv.URL)

	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	_ = resp.Body.Close()
}

func TestNewHTTPClient_BlocksLoopbackServerByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()

	_, err := NewHTTPClient(HTTPOptions{}).Get(srv.URL)

	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
}

func TestNewHTTPClient_DoesNotFollowRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("redirect target was contacted")
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	resp, err := NewHTTPClient(HTTPOptions{AllowInsecure: true}).Get(redirector.URL)

	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want the 302 returned as-is", resp.StatusCode)
	}
}
