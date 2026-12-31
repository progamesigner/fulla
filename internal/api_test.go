package fulla

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

func TestSealed(t *testing.T) {
	line := "syn1.a.b." + strings.Repeat("_", maxSize-9)
	for _, s := range []string{line, line + "\n", line + "\r\n"} {
		if got, err := readSealed(strings.NewReader(s)); err != nil || got != line {
			t.Fatal("rejected valid line")
		}
	}
	for _, s := range []string{"plain", "syn1.a..b", "syn1.a.b.c.d", "syn1.a.b./", "syn1.a.b.c=", "syn1.a.b.c\n\n", line + "a"} {
		if _, err := readSealed(strings.NewReader(s)); err == nil {
			t.Errorf("accepted invalid input of length %d", len(s))
		}
	}
}

func TestItems(t *testing.T) {
	dsn := os.Getenv("FULLA_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("set FULLA_TEST_POSTGRES_URL to a migrated test database")
	}
	db, err := open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwk, err := json.Marshal(jose.JSONWebKey{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	var revoked atomic.Bool
	prefix := rand.Text()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/introspect", func(w http.ResponseWriter, r *http.Request) {
		token, err := jwt.ParseSigned(r.FormValue("client_assertion"), []jose.SignatureAlgorithm{jose.ES256})
		var claims jwt.Claims
		if err != nil || token.Claims(&key.PublicKey, &claims) != nil || claims.Subject != "https://fulla.example.org" {
			w.WriteHeader(403)
			return
		}
		tenant := r.FormValue("token")
		if tenant == "down" {
			w.WriteHeader(503)
			return
		}
		fmt.Fprintf(w, `{"active":%t,"kind":"instance","tenant":%q,"sub":"machine","scope":"other fulla"}`, !revoked.Load(), prefix+tenant)
	})
	issuer := httptest.NewTLSServer(mux)
	defer issuer.Close()
	auth, err := newLofn(config{URL: "https://fulla.example.org", Issuer: issuer.URL, PrivateKey: string(jwk)})
	if err != nil {
		t.Fatal(err)
	}
	auth.client = issuer.Client()
	h := handler(db, auth)
	call := func(tenant, method, tag, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		path := "/v1/items/key"
		if method == "LIST" {
			method, path = "GET", "/v1/items"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tenant)
		r.Header.Set("If-Match", tag)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if want != 0 && w.Code != want {
			t.Fatalf("%s %s: got %d, want %d", tenant, method, w.Code, want)
		}
		return w
	}
	const first = "syn1.A.B.C"
	const create = `"0"`
	call("a", "PUT", create, "plaintext", 400)
	call("a", "PUT", create, first, 204)
	call("a", "PUT", create, first, 409)
	got := call("a", "GET", "", "", 200)
	if got.Body.String() != first+"\n" {
		t.Fatal("wrong file")
	}
	tag := got.Header().Get("ETag")
	call("b", "GET", "", "", 404)
	call("b", "PUT", tag, first, 409)
	call("b", "DELETE", tag, "", 409)
	if call("b", "LIST", "", "", 200).Body.Len() != 0 {
		t.Fatal("cross-tenant list")
	}
	call("down", "GET", "", "", 503)
	revoked.Store(true)
	call("a", "GET", "", "", 401)
	revoked.Store(false)

	results := make(chan int, 2)
	for _, s := range []string{"syn1.D.E.F", "syn1.G.H.I"} {
		go func() { results <- call("a", "PUT", tag, s, 0).Code }()
	}
	a, b := <-results, <-results
	if !(a == 204 && b == 409 || a == 409 && b == 204) {
		t.Fatalf("concurrent writes: %d, %d", a, b)
	}
	current := call("a", "GET", "", "", 200).Header().Get("ETag")
	call("a", "DELETE", tag, "", 409)
	call("a", "DELETE", current, "", 204)
	call("a", "GET", "", "", 404)
	call("a", "PUT", create, first, 204)
	call("a", "DELETE", tag, "", 409)
}

func TestSilentDatabaseFails(t *testing.T) {
	dsn := os.Getenv("FULLA_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("set FULLA_TEST_POSTGRES_URL to a migrated test database")
	}
	db, err := open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var idle string
	if err := db.QueryRow("SHOW idle_in_transaction_session_timeout").Scan(&idle); err != nil || idle != "3s" {
		t.Fatalf("idle timeout %q: %v", idle, err)
	}
	start := time.Now()
	if _, err := db.Exec("SELECT pg_sleep(15)"); err == nil || time.Since(start) > silence+3*time.Second {
		t.Fatal("waited past the limit", time.Since(start), err)
	}
}
