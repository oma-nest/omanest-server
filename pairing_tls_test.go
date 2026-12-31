package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

// This entire transport fixture is test-only. It is not a Hub listener mode,
// client implementation, bundle loader, or certificate provisioning path.
type pairingTLSFixture struct {
	server *httptest.Server
	roots  *x509.CertPool
	pin    [sha256.Size]byte
	calls  atomic.Int64
}

func newPairingTLSFixture(t *testing.T, handler http.Handler) *pairingTLSFixture {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("cannot generate ephemeral test key")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal("cannot generate test certificate serial")
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Synthetic loopback test Hub"},
		NotBefore:    now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:        true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal("cannot create ephemeral test certificate")
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal("cannot parse test certificate")
	}
	fixture := &pairingTLSFixture{roots: x509.NewCertPool(), pin: sha256.Sum256(der)}
	fixture.roots.AddCert(cert)
	// No default, wildcard, LAN, IPv6, fixed port, or production listener.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal("cannot bind synthetic loopback TLS fixture")
	}
	fixture.server = &httptest.Server{
		Listener: listener,
		TLS:      &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}},
		Config: &http.Server{
			ErrorLog: log.New(io.Discard, "", 0),
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fixture.calls.Add(1)
				handler.ServeHTTP(w, r)
			}),
		},
	}
	fixture.server.StartTLS()
	t.Cleanup(fixture.server.Close)
	return fixture
}

var errPairingTLSOrigin = errors.New("test pairing requires its exact loopback HTTPS origin")
var errPairingTLSPin = errors.New("test pairing certificate pin mismatch")

type pairingTLSTransport struct {
	origin    string
	transport *http.Transport
}

func (p *pairingTLSTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != p.origin || r.URL.User != nil {
		return nil, errPairingTLSOrigin
	}
	return p.transport.RoundTrip(r)
}

func (p *pairingTLSTransport) CloseIdleConnections() { p.transport.CloseIdleConnections() }

func newPairingTLSClient(origin string, roots *x509.CertPool, pin [sha256.Size]byte) (*http.Client, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || roots == nil {
		return nil, errPairingTLSOrigin
	}
	transport := &http.Transport{
		Proxy:               nil, // Never consult proxy environment variables or a default transport.
		TLSHandshakeTimeout: 5 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    roots,
			// Normal chain, lifetime and IP-SAN verification runs first.
			// This callback runs in the handshake, before HTTP sends the body.
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.VerifiedChains) == 0 || len(cs.PeerCertificates) == 0 || sha256.Sum256(cs.PeerCertificates[0].Raw) != pin {
					return errPairingTLSPin
				}
				return nil
			},
		},
	}
	return &http.Client{
		Transport:     &pairingTLSTransport{origin: u.Host, transport: transport},
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

func pairingTLSClient(t *testing.T, fixture *pairingTLSFixture, roots *x509.CertPool, pin [sha256.Size]byte) *http.Client {
	t.Helper()
	client, err := newPairingTLSClient(fixture.server.URL, roots, pin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.CloseIdleConnections)
	return client
}

func pairingTLSRequest(t *testing.T, client *http.Client, endpoint, invite string) (*http.Response, error) {
	t.Helper()
	body, err := json.Marshal(obj{"invite": invite})
	if err != nil {
		t.Fatal("cannot encode synthetic invitation")
	}
	request, err := http.NewRequest("POST", endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal("cannot create synthetic enrollment request")
	}
	request.Header.Set("Content-Type", "application/json")
	return client.Do(request)
}

func requirePairingTLSEnrolled(t *testing.T, h *hub, client *http.Client, fixture *pairingTLSFixture, id string, invite pairingInvitation) {
	t.Helper()
	response, err := pairingTLSRequest(t, client, fixture.server.URL+"/api/enroll", invite.Invite)
	if err != nil {
		t.Fatal("trusted matching-pin enrollment failed")
	}
	defer response.Body.Close()
	var got pairingEnrollment
	if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&got) != nil || got.DeviceID != id || len(got.Token) != 43 || got.Token == invite.Invite {
		t.Fatal("TLS enrollment did not return the existing deviceId/token response")
	}
	if fixture.calls.Load() != 1 {
		t.Fatal("expected exactly one HTTP handler call")
	}
	call(t, h, got.Token, "/api/policy", nil, 200, nil)
	pairingDenied(t, h, "", "/api/enroll", obj{"invite": invite.Invite}, 401)
}

func TestPairingTLSCertificatePin(t *testing.T) {
	for _, wrongFirst := range []bool{false, true} {
		name := "matching-pin"
		if wrongFirst {
			name = "wrong-pin-then-same-invitation"
		}
		t.Run(name, func(t *testing.T) {
			h := start(t, t.TempDir())
			id := pairingDevice(t, h)
			invite := pairingInvite(t, h, id)
			fixture := newPairingTLSFixture(t, h)
			if wrongFirst {
				wrong := fixture.pin
				wrong[0] ^= 1
				client := pairingTLSClient(t, fixture, fixture.roots, wrong)
				before := householdBytes(t, h)
				response, err := pairingTLSRequest(t, client, fixture.server.URL+"/api/enroll", invite.Invite)
				if response != nil {
					response.Body.Close()
				}
				if !errors.Is(err, errPairingTLSPin) || fixture.calls.Load() != 0 || !bytes.Equal(before, householdBytes(t, h)) {
					t.Fatal("wrong pin must fail before any HTTP handler call or invitation consumption")
				}
			}
			client := pairingTLSClient(t, fixture, fixture.roots, fixture.pin)
			requirePairingTLSEnrolled(t, h, client, fixture, id, invite)
		})
	}
}

func TestPairingTLSRequiresTrustAndPin(t *testing.T) {
	h := start(t, t.TempDir())
	id := pairingDevice(t, h)
	invite := pairingInvite(t, h, id)
	fixture := newPairingTLSFixture(t, h)
	// A matching fingerprint alone cannot override standard certificate trust.
	client := pairingTLSClient(t, fixture, x509.NewCertPool(), fixture.pin)
	before := householdBytes(t, h)
	response, err := pairingTLSRequest(t, client, fixture.server.URL+"/api/enroll", invite.Invite)
	if response != nil {
		response.Body.Close()
	}
	if err == nil || fixture.calls.Load() != 0 || !bytes.Equal(before, householdBytes(t, h)) {
		t.Fatal("untrusted certificate must fail before HTTP even with a matching pin")
	}
	requirePairingTLSEnrolled(t, h, pairingTLSClient(t, fixture, fixture.roots, fixture.pin), fixture, id, invite)
}

func TestPairingTLSNoRedirect(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, scheme := range []string{"https", "http"} {
			t.Run(http.StatusText(status)+"/"+scheme, func(t *testing.T) {
				h := start(t, t.TempDir())
				id := pairingDevice(t, h)
				invite := pairingInvite(t, h, id)
				target := newPairingTLSFixture(t, h)
				location := scheme + target.server.URL[len("https"):] + "/api/enroll"
				// Redirect behavior is a synthetic intermediary, not a Hub route.
				redirect := newPairingTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					http.Redirect(w, r, location, status)
				}))
				client := pairingTLSClient(t, redirect, redirect.roots, redirect.pin)
				response, err := pairingTLSRequest(t, client, redirect.server.URL+"/api/enroll", invite.Invite)
				if err != nil {
					t.Fatal("expected an unfollowed redirect response")
				}
				response.Body.Close()
				if response.StatusCode != status || redirect.calls.Load() != 1 || target.calls.Load() != 0 {
					t.Fatal("enrollment must not follow a redirect or replay its invitation")
				}
				requirePairingTLSEnrolled(t, h, pairingTLSClient(t, target, target.roots, target.pin), target, id, invite)
			})
		}
	}
}

func TestPairingTLSNoFallback(t *testing.T) {
	h := start(t, t.TempDir())
	id := pairingDevice(t, h)
	invite := pairingInvite(t, h, id)
	fixture := newPairingTLSFixture(t, h)
	other := newPairingTLSFixture(t, h)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(name, other.server.URL)
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		t.Setenv(name, "")
	}
	client := pairingTLSClient(t, fixture, fixture.roots, fixture.pin)
	transport := client.Transport.(*pairingTLSTransport).transport
	// Go's environment proxy helper bypasses loopback anyway. Inspect Proxy
	// explicitly as well so this test cannot pass merely due to that bypass.
	if transport.Proxy != nil || transport.TLSClientConfig.InsecureSkipVerify || transport.TLSClientConfig.RootCAs == nil {
		t.Fatal("fixture must use explicit trust and no proxy")
	}
	for _, endpoint := range []string{"http" + fixture.server.URL[len("https"):] + "/api/enroll", other.server.URL + "/api/enroll"} {
		response, err := pairingTLSRequest(t, client, endpoint, invite.Invite)
		if response != nil {
			response.Body.Close()
		}
		if !errors.Is(err, errPairingTLSOrigin) || fixture.calls.Load() != 0 || other.calls.Load() != 0 {
			t.Fatal("HTTP and alternate-origin requests must fail before transport")
		}
	}
	requirePairingTLSEnrolled(t, h, client, fixture, id, invite)
	if other.calls.Load() != 0 {
		t.Fatal("proxy or alternate origin received an HTTP request")
	}
}

func TestPairingTLSStandardCertificateValidation(t *testing.T) {
	for _, name := range []string{"wrong-name", "expired"} {
		t.Run(name, func(t *testing.T) {
			h := start(t, t.TempDir())
			id := pairingDevice(t, h)
			invite := pairingInvite(t, h, id)
			fixture := newPairingTLSFixture(t, h)
			client := pairingTLSClient(t, fixture, fixture.roots, fixture.pin)
			config := client.Transport.(*pairingTLSTransport).transport.TLSClientConfig
			if name == "wrong-name" {
				config.ServerName = "synthetic.invalid"
			} else {
				config.Time = func() time.Time { return time.Now().Add(2 * time.Hour) }
			}
			response, err := pairingTLSRequest(t, client, fixture.server.URL+"/api/enroll", invite.Invite)
			if response != nil {
				response.Body.Close()
			}
			var verification *tls.CertificateVerificationError
			if !errors.As(err, &verification) || fixture.calls.Load() != 0 {
				t.Fatal("matching pin must not bypass normal certificate verification")
			}
			requirePairingTLSEnrolled(t, h, pairingTLSClient(t, fixture, fixture.roots, fixture.pin), fixture, id, invite)
		})
	}
}
