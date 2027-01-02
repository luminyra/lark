//go:build integration

package e2e

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/mint"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/workload"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const trustDomain = "test.internal"

// platform is a certificate authority that gives services their identities.
type platform struct {
	t   testing.TB
	ca  *mint.CA
	dir string
}

func newPlatform(t testing.TB) *platform {
	t.Helper()
	ca, err := mint.NewCA("test")
	if err != nil {
		t.Fatal(err)
	}
	return &platform{t: t, ca: ca, dir: t.TempDir()}
}

// config issues service a certificate and returns the section that uses it.
func (p *platform) config(service string) workload.Config {
	p.t.Helper()
	pair, err := p.ca.Issue(mint.Leaf{Hosts: []string{service, workload.ID(trustDomain, service)}, TTL: time.Hour})
	if err != nil {
		p.t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		path := filepath.Join(p.dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			p.t.Fatal(err)
		}
		return path
	}
	return workload.Config{
		Enabled: true, TrustDomain: trustDomain, CertFile: write(service+".pem", pair.Cert), KeyFile: write(service+"-key.pem", pair.Key),
		CAFile: write("ca.pem", p.ca.PEM()),
	}
}

func (p *platform) identity(service string) *workload.Identity {
	p.t.Helper()
	id, err := workload.New(p.config(service), service, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	return id
}

// section is lark's identity section, with more lines of TOML.
func (p *platform) section(more string) string {
	c := p.config("lark")
	return fmt.Sprintf("\n[identity]\nenabled = true\ntrust_domain = %q\ncert_file = %q\nkey_file = %q\nca_file = %q\n%s", trustDomain, c.CertFile, c.KeyFile, c.CAFile, more)
}

// adminCode calls AdminService as e.as and returns the status of the answer,
// or Unavailable when no connection comes about.
func adminCode(t *testing.T, e *env) codes.Code {
	t.Helper()
	client, ctx := e.admin(appID, "")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := client.GetDirectAccess(ctx, &chatv1.GetDirectAccessRequest{UserId: "ada", PeerId: "bob"})
	return status.Code(err)
}

// refusedHTTP reports whether lark's HTTP listener turns client away before
// it answers a request.
func refusedHTTP(t *testing.T, e *env, client *http.Client) bool {
	t.Helper()
	defer client.CloseIdleConnections()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+e.addrs["http"].String()+"/v1/conversations", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(r)
	if err != nil {
		return true
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return false
}

// With an identity, both listeners serve the services that callers names and
// nobody else, and lark reads ward's keys and push tokens with its own
// certificate. Requests over pier and the internal listener are as before.
func TestIdentity(t *testing.T) {
	t.Parallel()
	p := newPlatform(t)
	e := start(t, settings{ward: p.identity("ward"), extra: p.section(`callers = ["quay", "shop"]`)})
	quay, shop, other := p.identity("quay"), p.identity("shop"), p.identity("weir")

	// quay forwards a user's token: ward's keys, which check it, came from
	// ward over mutual TLS.
	e.as = quay
	group := e.group("ada", "bob")
	// quay signs who the user is.
	e.viaGateway = true
	if code, problem := e.api("ada", http.MethodGet, "/v1/conversations", nil, nil); code != http.StatusOK {
		t.Fatalf("a signed identity: %d %v", code, problem)
	}
	// An app's backend calls AdminService with its key.
	e.as = shop
	if c := adminCode(t, e); c != codes.OK {
		t.Fatalf("shop over gRPC: %v", c)
	}
	// ward answers for the push tokens, and pier's requests need no
	// certificate.
	e.ward.setTargets("bob", target("s1", "apns", "token-bob", ""))
	e.send("ada", "s1", group.GetConversationId(), "m-1", "hello")
	if s := e.push.next(t); s.Token != "token-bob" {
		t.Fatalf("pushed to %q", s.Token)
	}
	if code, body := e.internal("/readyz"); code != http.StatusOK {
		t.Fatalf("/readyz of the internal listener: %d %s", code, body)
	}

	// A service that callers does not name, one of another authority, and
	// callers without a certificate are turned away by both listeners.
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(p.ca.PEM())
	anonymous := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "lark"}}}
	if !refusedHTTP(t, e, anonymous) {
		t.Error("HTTP served a caller without a certificate")
	}
	foreign := newPlatform(t).config("quay")
	pair, err := tls.LoadX509KeyPair(foreign.CertFile, foreign.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	forged := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "lark", Certificates: []tls.Certificate{pair}}}}
	if !refusedHTTP(t, e, forged) {
		t.Error("HTTP served a certificate of another authority")
	}
	if !refusedHTTP(t, e, other.HTTPClient("lark")) {
		t.Error("HTTP served a service that callers does not name")
	}
	e.as = other
	if c := adminCode(t, e); c != codes.Unavailable {
		t.Errorf("gRPC for a service that callers does not name: %v", c)
	}
	e.as = nil // plain text
	if c := adminCode(t, e); c != codes.Unavailable {
		t.Errorf("gRPC in plain text: %v", c)
	}
}

// With client_certs = "optional", callers without a certificate are served
// too, and a service token of ward names the service then: one that callers
// does not name is refused, whichever way it proves itself.
func TestIdentityOptionalCertificates(t *testing.T) {
	t.Parallel()
	p := newPlatform(t)
	e := start(t, settings{ward: p.identity("ward"), extra: p.section(`callers = ["quay", "shop"]
client_certs = "optional"
tokens = { issuer = "` + issuer + `", jwks_url = "{ward}/.well-known/jwks.json", service = "ward" }
`)})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(p.ca.PEM())
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "lark"}}}
	defer client.CloseIdleConnections()
	token := func(service string) string {
		tok, err := e.ward.signer.Sign(t.Context(), seal.Token{Subject: workload.ID(trustDomain, service), Audience: []string{"lark"}, TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	user := "Bearer " + e.ward.token("ada", "web-ada")
	get := func(service string) int {
		t.Helper()
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+e.addrs["http"].String()+"/v1/conversations", nil)
		r.Header.Set("Authorization", user)
		if service != "" {
			r.Header.Set(workload.Header, "Bearer "+service)
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	for _, c := range []struct {
		name, token string
		want        int
	}{
		{"no service", "", http.StatusOK},
		{"quay's token", token("quay"), http.StatusOK},
		{"weir's token", token("weir"), http.StatusForbidden},
		{"a user's token as a service's", e.ward.token("ada", "web-ada"), http.StatusUnauthorized},
	} {
		if got := get(c.token); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// The same over gRPC.
	e.as = p.identity("quay")
	admin, ctx := e.admin(appID, "")
	ask := func(ctx context.Context) codes.Code {
		_, err := admin.GetDirectAccess(ctx, &chatv1.GetDirectAccessRequest{UserId: "ada", PeerId: "bob"})
		return status.Code(err)
	}
	if c := ask(metadata.AppendToOutgoingContext(ctx, workload.MetadataKey, "Bearer "+token("quay"))); c != codes.OK {
		t.Errorf("quay over gRPC: %v", c)
	}
	// A token must name the service of the certificate.
	if c := ask(metadata.AppendToOutgoingContext(ctx, workload.MetadataKey, "Bearer "+token("weir"))); c != codes.Unauthenticated {
		t.Errorf("quay with weir's token: %v", c)
	}
	if !refusedHTTP(t, e, p.identity("weir").HTTPClient("lark")) {
		t.Error("HTTP served a certificate that callers does not name")
	}
}

// lark reads its certificate and its authorities again while it runs: a
// platform changes to another authority without a restart, by trusting both,
// renewing lark, and trusting the next alone.
func TestIdentityRenewal(t *testing.T) {
	t.Parallel()
	p, next := newPlatform(t), newPlatform(t)
	e := start(t, settings{ward: p.identity("ward"), extra: p.section("callers = [\"quay\"]\nreload_interval = \"100ms\"\n")})
	files := p.config("quay")
	both := x509.NewCertPool()
	both.AppendCertsFromPEM(p.ca.PEM())
	both.AppendCertsFromPEM(next.ca.PEM())
	quay := func(files workload.Config) *tls.Config {
		pair, err := tls.LoadX509KeyPair(files.CertFile, files.KeyFile)
		if err != nil {
			t.Fatal(err)
		}
		// The certificate is sent whichever authorities lark asks for.
		return &tls.Config{RootCAs: both, ServerName: "lark", GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &pair, nil }}
	}
	refused := func(quay *tls.Config) bool {
		return refusedHTTP(t, e, &http.Client{Transport: &http.Transport{TLSClientConfig: quay.Clone()}})
	}
	replace := func(path string, data []byte) {
		if err := os.WriteFile(path+".new", data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	old, renewed := quay(files), quay(next.config("quay"))
	if refused(old) || !refused(renewed) {
		t.Fatal("lark does not trust its own authority alone")
	}

	replace(files.CAFile, append(p.ca.PEM(), next.ca.PEM()...))
	eventually(t, "both authorities trusted", func() bool { return !refused(renewed) })
	if refused(old) {
		t.Error("the authority that was there is trusted no more")
	}

	pair, err := next.ca.Issue(mint.Leaf{Hosts: []string{"lark", workload.ID(trustDomain, "lark")}, TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	replace(filepath.Join(p.dir, "lark-key.pem"), pair.Key)
	replace(filepath.Join(p.dir, "lark.pem"), pair.Cert)
	// Over gRPC, by a service that trusts the next authority alone.
	e.as = next.identity("quay")
	eventually(t, "the renewed certificate", func() bool { return adminCode(t, e) == codes.OK })

	replace(files.CAFile, next.ca.PEM())
	eventually(t, "the old authority dropped", func() bool { return refused(old) })
	if refused(renewed) || adminCode(t, e) != codes.OK {
		t.Error("the next authority is refused")
	}
}
