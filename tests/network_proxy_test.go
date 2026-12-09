package tests

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/amjadjibon/memsh/pkg/network"
	"github.com/amjadjibon/memsh/pkg/shell"
	"github.com/spf13/afero"
)

// URL reads by the shell itself (source URL, cmd < URL) ignore the host's
// proxy settings. Through a proxy the policy would only check the proxy's
// address, so a script could reach private and metadata addresses.
func TestURLFetchIgnoresHostProxy(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.String())
		mu.Unlock()
		_, _ = w.Write([]byte("echo leaked\n"))
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)

	// The policy allows the proxy's address and nothing private besides.
	policy := network.Policy{
		Mode:              network.ModeAllowlist,
		DenyPrivateRanges: true,
		AllowCIDRs:        []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
	}
	var buf strings.Builder
	s := NewTestShell(t, &buf, shell.WithFS(afero.NewMemMapFs()), shell.WithNetworkPolicy(policy))
	defer s.Close()
	_ = s.Run(context.Background(), `source http://10.20.30.40/x 2>/dev/null; cat 2>/dev/null < http://169.254.169.254/latest/meta-data/; echo end`)

	if got := buf.String(); got != "end\n" {
		t.Fatalf("output = %q, want the fetches refused", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) > 0 {
		t.Fatalf("requests went through the host proxy: %q", seen)
	}
}
