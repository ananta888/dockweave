package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ananta888/dockweave/internal/credentialbroker"
)

func oauthProviderConfigFixture(tokenURL string) *credentialbroker.OAuthConfig {
	return &credentialbroker.OAuthConfig{
		TokenURL:     tokenURL,
		AuthorizeURL: "https://example.com/oauth/authorize",
		ClientID:     "test-client",
		Scope:        "openid profile",
	}
}

func TestOAuthChallenge(t *testing.T) {
	// PKCE S256: challenge = base64url(SHA256(verifier)).
	sum := sha256.Sum256([]byte("verifier"))
	want := base64.RawURLEncoding.EncodeToString(sum[:])
	if got := oauthChallenge("verifier"); got != want {
		t.Fatalf("challenge = %q, want %q", got, want)
	}
	if len(oauthChallenge("v")) != 43 {
		t.Fatalf("challenge length = %d, want 43", len(oauthChallenge("v")))
	}
}

func TestOAuthVerifierAndState(t *testing.T) {
	v1, err := oauthVerifier()
	if err != nil {
		t.Fatal(err)
	}
	v2, err := oauthVerifier()
	if err != nil {
		t.Fatal(err)
	}
	if v1 == v2 {
		t.Fatal("verifiers must be random")
	}
	s, err := oauthRandomHex(16)
	if err != nil || len(s) != 32 {
		t.Fatalf("state = %q err=%v", s, err)
	}
}

func TestExchangeOAuthCode(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		_ = r.ParseForm()
		gotBody = r.PostForm.Encode()
		if r.PostForm.Get("grant_type") != "authorization_code" {
			t.Errorf("grant_type = %q", r.PostForm.Get("grant_type"))
		}
		if r.PostForm.Get("code") != "the-code" || r.PostForm.Get("code_verifier") != "v" {
			t.Errorf("code/verifier missing")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt","id_token":"idt","expires_in":3600,"token_type":"Bearer"}`))
	}))
	defer srv.Close()

	o := oauthProviderConfigFixture(srv.URL)
	bundle, err := exchangeOAuthCode(t.Context(), o, "the-code", "http://cb", "v", "the-state")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(bundle), &m); err != nil {
		t.Fatal(err)
	}
	if m["type"] != "oauth" || m["access_token"] != "at" || m["refresh_token"] != "rt" || m["id_token"] != "idt" {
		t.Fatalf("bundle = %v", m)
	}
	if _, ok := m["expires_at"]; !ok {
		t.Fatal("bundle lacks expires_at")
	}
	if !strings.Contains(gotBody, "redirect_uri=http%3A%2F%2Fcb") {
		t.Fatalf("form = %s", gotBody)
	}
}

func TestExchangeOAuthCodeRejectsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	defer srv.Close()
	o := oauthProviderConfigFixture(srv.URL)
	if _, err := exchangeOAuthCode(t.Context(), o, "bad", "cb", "v", "the-state"); err == nil {
		t.Fatal("expected error for HTTP 400")
	}
}

// Claude Code's token endpoint expects a JSON body (not form-urlencoded) and
// requires the state echoed back.
func TestExchangeOAuthCodeJSON(t *testing.T) {
	var gotCT, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		b := make([]byte, 1024)
		n, _ := r.Body.Read(b)
		gotBody = string(b[:n])
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt","expires_in":3600}`))
	}))
	defer srv.Close()

	o := oauthProviderConfigFixture(srv.URL)
	o.TokenJSON = true
	bundle, err := exchangeOAuthCode(t.Context(), o, "the-code", "http://cb", "v", "the-state")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotCT, "application/json") {
		t.Fatalf("content-type = %q, want JSON", gotCT)
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(gotBody), &m); err != nil {
		t.Fatalf("body is not JSON: %s", gotBody)
	}
	if m["grant_type"] != "authorization_code" || m["code"] != "the-code" || m["state"] != "the-state" || m["code_verifier"] != "v" {
		t.Fatalf("json body = %v", m)
	}
	if bundle == "" {
		t.Fatal("empty bundle")
	}
}
