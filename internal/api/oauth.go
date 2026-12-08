package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ananta888/dockweave/internal/credentialbroker"
)

// OAuth subscription login (authorization-code + PKCE). The public OAuth
// clients of ChatGPT Codex and Claude Code register only a loopback redirect
// (http://localhost:{port}/callback), exactly like their own CLIs. We therefore
// spin up a short-lived loopback listener on a random port, use it as the
// redirect, and store the resulting OAuth bundle in the broker vault. In-flight
// logins live only in memory; a daemon restart invalidates an unfinished login,
// never a stored credential.

// oauthLoginState is one in-flight OAuth login.
type oauthLoginState struct {
	Provider   string
	Credential string
	Verifier   string
	Redirect   string
	Expires    time.Time
}

var oauthLogins = struct {
	sync.Mutex
	m map[string]oauthLoginState
}{m: map[string]oauthLoginState{}}

const oauthLoginTTL = 10 * time.Minute

func oauthRandomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func oauthVerifier() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func oauthChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// oauthProvider returns the OAuth-enabled provider, or nil.
func oauthProvider(name string) *credentialbroker.Provider {
	p, ok := credentialbroker.DefaultProviders()[name]
	if !ok || p.OAuth == nil || p.OAuth.AuthorizeURL == "" {
		return nil
	}
	return &p
}

// oauthStart begins a browser login. It opens a loopback listener and returns
// the authorize URL (the frontend opens it in a new tab).
func (s *Server) oauthStart(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	prov := oauthProvider(provider)
	if prov == nil {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("provider has no OAuth login"))
		return
	}
	credential := strings.TrimSpace(r.URL.Query().Get("credential"))
	if credential == "" {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("credential is required"))
		return
	}
	state, err := oauthRandomHex(16)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err)
		return
	}
	verifier, err := oauthVerifier()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err)
		return
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err)
		return
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirect := fmt.Sprintf("http://localhost:%d/callback", port)

	oauthLogins.Lock()
	oauthLogins.m[state] = oauthLoginState{
		Provider: provider, Credential: credential, Verifier: verifier,
		Redirect: redirect, Expires: time.Now().Add(oauthLoginTTL),
	}
	oauthLogins.Unlock()
	go s.serveOAuthLoopback(ln, state, oauthLoginTTL)

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", prov.OAuth.ClientID)
	q.Set("redirect_uri", redirect)
	q.Set("scope", prov.OAuth.Scope)
	q.Set("code_challenge", oauthChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	writeJSON(w, http.StatusOK, map[string]string{
		"authorize_url": prov.OAuth.AuthorizeURL + "?" + q.Encode(),
		"state":         state,
	})
}

// serveOAuthLoopback serves the /callback endpoint of one login on a random
// loopback port, then shuts down. The browser hits it directly (no gateway).
func (s *Server) serveOAuthLoopback(ln net.Listener, state string, ttl time.Duration) {
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		gotState := r.URL.Query().Get("state")
		oauthLogins.Lock()
		entry, ok := oauthLogins.m[gotState]
		delete(oauthLogins.m, gotState)
		oauthLogins.Unlock()
		if !ok || entry.Expires.Before(time.Now()) || code == "" || gotState != state {
			http.Error(w, "invalid or expired login state", http.StatusBadRequest)
			return
		}
		prov := oauthProvider(entry.Provider)
		bundle, err := exchangeOAuthCode(r.Context(), prov.OAuth, code, entry.Redirect, entry.Verifier, state)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		if s.Broker == nil {
			http.Error(w, "credential broker unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := s.Broker.PutSecret(r.Context(), entry.Credential, entry.Provider, bundle); err != nil {
			http.Error(w, "store credential: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, "<html><body style=\"font-family:sans-serif;padding:2rem\"><h3>Anmeldung erfolgreich</h3><p>Das OAuth-Bundle für <code>"+entry.Credential+"</code> wurde im Vault abgelegt. Du kannst dieses Fenster schließen.</p></body></html>")
		go func() { _ = ln.Close() }()
	})
	srv := &http.Server{Handler: mux}
	_ = srv.Serve(ln)
}

// oauthTokenResponse is the token-endpoint answer of the authorization-code grant.
type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int64  `json:"expires_in"`
	TokenType    string `json:"token_type"`
}

// exchangeOAuthCode swaps the authorization code for an OAuth bundle (JSON).
func exchangeOAuthCode(ctx context.Context, o *credentialbroker.OAuthConfig, code, redirect, verifier, state string) (string, error) {
	var req *http.Request
	var err error
	if o.TokenJSON {
		// Claude Code: the token endpoint expects a JSON body and requires the
		// state echoed back (it ties the PKCE verifier to that state).
		body := map[string]string{
			"grant_type":    "authorization_code",
			"code":          code,
			"redirect_uri":  redirect,
			"client_id":     o.ClientID,
			"code_verifier": verifier,
			"state":         state,
		}
		raw, _ := json.Marshal(body)
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, o.TokenURL, strings.NewReader(string(raw)))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
	} else {
		form := url.Values{}
		form.Set("grant_type", "authorization_code")
		form.Set("code", code)
		form.Set("redirect_uri", redirect)
		form.Set("client_id", o.ClientID)
		form.Set("code_verifier", verifier)
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, o.TokenURL, strings.NewReader(form.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	}
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	// A recognisable User-Agent avoids Cloudflare bot-management 429s on
	// platform.claude.com (Go's default UA is often rate-limited).
	req.Header.Set("User-Agent", "dockweave-oauth/1.0")

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("token endpoint: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := string(body)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return "", fmt.Errorf("token endpoint returned HTTP %d: %s", resp.StatusCode, msg)
	}
	var tr oauthTokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return "", errors.New("token endpoint returned invalid JSON")
	}
	if tr.AccessToken == "" {
		return "", errors.New("token endpoint returned no access token")
	}
	bundle := map[string]any{
		"type":          "oauth",
		"access_token":  tr.AccessToken,
		"refresh_token": tr.RefreshToken,
	}
	if tr.IDToken != "" {
		bundle["id_token"] = tr.IDToken
	}
	if tr.ExpiresIn > 0 {
		bundle["expires_at"] = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
