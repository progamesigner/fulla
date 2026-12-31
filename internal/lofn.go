package fulla

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

type machine struct{ Tenant, Sub string }

type lofn struct {
	issuer, service string
	client          *http.Client
	signer          jose.Signer
}

func newLofn(c config) (lofn, error) {
	var key jose.JSONWebKey
	if json.Unmarshal([]byte(c.PrivateKey), &key) != nil {
		return lofn{}, errors.New("invalid private_key")
	}
	k, ok := key.Key.(*ecdsa.PrivateKey)
	if !ok || !key.Valid() || k.Curve != elliptic.P256() {
		return lofn{}, errors.New("expected a private P-256 JWK")
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, new(jose.SignerOptions).WithType("client-authentication+jwt"))
	return lofn{c.Issuer, c.URL, &http.Client{Timeout: 5 * time.Second, CheckRedirect: noRedirect}, signer}, err
}

func (l lofn) authenticate(ctx context.Context, header string) (machine, int) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return machine{}, 401
	}
	now := time.Now()
	assertion, err := jwt.Signed(l.signer).Claims(map[string]any{
		"iss": l.service, "sub": l.service, "aud": l.issuer, "jti": rand.Text(),
		"iat": now.Unix(), "exp": now.Add(30 * time.Second).Unix(),
	}).Serialize()
	if err != nil {
		slog.Error("Lofn: sign assertion", "error", err)
		return machine{}, 503
	}
	form := url.Values{"token": {token}, "client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}, "client_assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, "POST", l.issuer+"/oauth/introspect", strings.NewReader(form.Encode()))
	if err != nil {
		slog.Error("Lofn: build introspection request", "error", err)
		return machine{}, 503
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := l.client.Do(req)
	if err != nil {
		slog.Error("Lofn: introspect", "error", err)
		return machine{}, 503
	}
	defer resp.Body.Close()
	var result struct {
		machine
		Active      *bool
		Kind, Scope string
	}
	if resp.StatusCode != 200 {
		slog.Error("Lofn: introspect", "status", resp.StatusCode)
		return machine{}, 503
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		slog.Error("Lofn: read introspection response", "error", err)
		return machine{}, 503
	}
	if json.Unmarshal(body, &result) != nil || result.Active == nil {
		slog.Error("Lofn: invalid introspection response")
		return machine{}, 503
	}
	if !*result.Active {
		return machine{}, 401
	}
	if result.Kind != "instance" || result.Tenant == "" || result.Sub == "" || !slices.Contains(strings.Split(result.Scope, " "), "fulla") {
		return machine{}, 403
	}
	return result.machine, 0
}
