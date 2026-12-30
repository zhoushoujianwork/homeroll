package connector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	DefaultGoogleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	DefaultGoogleTokenURL    = "https://oauth2.googleapis.com/token"
	DefaultGoogleUserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"

	GoogleScopePickerReadOnly   = "https://www.googleapis.com/auth/photospicker.mediaitems.readonly"
	GoogleScopePhotosAppendOnly = "https://www.googleapis.com/auth/photoslibrary.appendonly"
	GoogleScopePhotosAppCreated = "https://www.googleapis.com/auth/photoslibrary.readonly.appcreateddata"
	GoogleScopeOpenID           = "openid"
	GoogleScopeEmail            = "email"
	GoogleScopeProfile          = "profile"
)

// GooglePhotosReadOnlyScopes are requested by default when connecting Google Photos as a read-only source.
var GooglePhotosReadOnlyScopes = []string{
	GoogleScopePickerReadOnly,
	GoogleScopeOpenID,
	GoogleScopeEmail,
	GoogleScopeProfile,
}

// GooglePhotosWriteScopes are requested when enabling Google Photos as a full-backup destination.
var GooglePhotosWriteScopes = []string{
	GoogleScopePickerReadOnly,
	GoogleScopePhotosAppendOnly,
	GoogleScopePhotosAppCreated,
	GoogleScopeOpenID,
	GoogleScopeEmail,
	GoogleScopeProfile,
}

// GoogleOAuthEndpoints allows tests to inject local httptest servers instead of Google production URLs.
type GoogleOAuthEndpoints struct {
	AuthURL     string
	TokenURL    string
	UserInfoURL string
	HTTPClient  *http.Client
}

func (e GoogleOAuthEndpoints) withDefaults() GoogleOAuthEndpoints {
	out := e
	if strings.TrimSpace(out.AuthURL) == "" {
		out.AuthURL = DefaultGoogleAuthURL
	}
	if strings.TrimSpace(out.TokenURL) == "" {
		out.TokenURL = DefaultGoogleTokenURL
	}
	if strings.TrimSpace(out.UserInfoURL) == "" {
		out.UserInfoURL = DefaultGoogleUserInfoURL
	}
	if out.HTTPClient == nil {
		out.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	return out
}

// GoogleOAuthSession manages a single RFC 8252 loopback OAuth2 + PKCE S256 authorization flow.
type GoogleOAuthSession struct {
	ID          string
	AuthURL     string
	RedirectURI string
	State       string
	AllowWrite  bool

	codeVerifier string
	initial      GoogleCredentials
	exchanging   bool
	scopes       []string
	store        *GoogleSecretStore
	endpoints    GoogleOAuthEndpoints
	listener     net.Listener
	server       *http.Server

	mu     sync.RWMutex
	state  string // "pending" | "connected" | "error"
	errMsg string
	closed bool
	done   chan struct{}
}

// Status returns the current state ("pending", "connected", or "error") and optional error message.
func (s *GoogleOAuthSession) Status() (string, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state, s.errMsg
}

// Close shuts down the loopback callback listener cleanly.
func (s *GoogleOAuthSession) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.done)
	s.initial = GoogleCredentials{}
	if s.state == "pending" {
		s.state, s.errMsg = "error", "OAuth authorization cancelled"
	}
	srv := s.server
	ln := s.listener
	s.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
}

func (s *GoogleOAuthSession) finish(st, errMsg string) {
	s.mu.Lock()
	if s.state == "pending" {
		s.state = st
		s.errMsg = errMsg
	}
	s.mu.Unlock()
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.Close()
	}()
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func generatePKCE() (verifier string, challenge string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

// StartGoogleOAuthFlow launches an RFC 8252 loopback HTTP listener on 127.0.0.1:0
// and prepares an OAuth2 + PKCE S256 authorization URL.
// When allowWrite is false (default), only read-only Picker + OpenID scopes are requested.
// When allowWrite is true, photoslibrary.appendonly + appcreateddata scopes and
// include_granted_scopes=true are requested for incremental backup destination authorization.
func StartGoogleOAuthFlow(store *GoogleSecretStore, endpoints GoogleOAuthEndpoints, allowWrite bool) (*GoogleOAuthSession, error) {
	if store == nil {
		store = &GoogleSecretStore{}
	}
	creds, ok, err := store.Load()
	if err != nil {
		return nil, err
	}
	if !ok || strings.TrimSpace(creds.ClientID) == "" {
		return nil, errors.New("Google OAuth client_id must be configured first")
	}
	ep := endpoints.withDefaults()

	verifier, challenge, err := generatePKCE()
	if err != nil {
		return nil, err
	}
	stateTok, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	sessionID, err := randomHex(8)
	if err != nil {
		return nil, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen oauth loopback: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/oauth/callback", port)

	scopes := GooglePhotosReadOnlyScopes
	if allowWrite {
		scopes = GooglePhotosWriteScopes
	}

	u, err := url.Parse(ep.AuthURL)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("invalid auth url: %w", err)
	}
	q := u.Query()
	q.Set("client_id", strings.TrimSpace(creds.ClientID))
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(scopes, " "))
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("state", stateTok)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if allowWrite {
		q.Set("include_granted_scopes", "true")
	}
	u.RawQuery = q.Encode()

	sess := &GoogleOAuthSession{
		ID:           "goauth_" + sessionID,
		AuthURL:      u.String(),
		RedirectURI:  redirectURI,
		State:        stateTok,
		AllowWrite:   allowWrite,
		codeVerifier: verifier,
		initial:      creds,
		done:         make(chan struct{}),
		scopes:       append([]string(nil), scopes...),
		store:        store,
		endpoints:    ep,
		listener:     ln,
		state:        "pending",
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/callback", sess.handleCallback)
	sess.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		_ = sess.server.Serve(ln)
	}()

	// Auto-expire abandoned loopback listeners after 10 minutes.
	go func() {
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-sess.done:
			return
		}
		sess.mu.Lock()
		if sess.state == "pending" {
			sess.state = "error"
			sess.errMsg = "OAuth authorization timed out"
		}
		sess.mu.Unlock()
		sess.Close()
	}()

	return sess, nil
}

func (s *GoogleOAuthSession) handleCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	q := r.URL.Query()
	if q.Get("state") != s.State {
		http.Error(w, "OAuth state mismatch", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if s.closed || s.exchanging || s.state != "pending" {
		s.mu.Unlock()
		http.Error(w, "Authorization is no longer pending", http.StatusConflict)
		return
	}
	s.exchanging = true
	initial := s.initial
	s.mu.Unlock()
	if errParam := strings.TrimSpace(q.Get("error")); errParam != "" {
		msg := googleOAuthFailure(errParam, http.StatusBadRequest)
		s.finish("error", msg)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, oauthErrorHTML, html.EscapeString(msg))
		return
	}
	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		msg := "missing authorization code"
		s.finish("error", msg)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, oauthErrorHTML, html.EscapeString(msg))
		return
	}

	// Only carry the application configuration across logins. A different
	// Google account may grant a token without a new refresh token.
	creds := GoogleCredentials{ClientID: initial.ClientID, ClientSecret: initial.ClientSecret, appBinding: initial.appBinding}
	tokRes, err := exchangeGoogleAuthCode(r.Context(), s.endpoints, creds, code, s.RedirectURI, s.codeVerifier)
	if err != nil {
		s.finish("error", err.Error())
		w.WriteHeader(http.StatusBadGateway)
		_, _ = fmt.Fprintf(w, oauthErrorHTML, html.EscapeString(err.Error()))
		return
	}

	creds.AccessToken = tokRes.AccessToken
	if tokRes.RefreshToken != "" {
		creds.RefreshToken = tokRes.RefreshToken
	}
	if tokRes.ExpiresIn > 0 {
		creds.Expiry = time.Now().UTC().Add(time.Duration(tokRes.ExpiresIn) * time.Second)
	}
	if strings.TrimSpace(tokRes.Scope) != "" {
		creds.Scopes = strings.Fields(tokRes.Scope)
	} else {
		creds.Scopes = append([]string(nil), s.scopes...)
	}

	if !slices.Contains(creds.Scopes, GoogleScopePickerReadOnly) {
		msg := "Google Photos Picker permission was not granted"
		s.finish("error", msg)
		http.Error(w, msg, http.StatusForbidden)
		return
	}
	if email, name, uErr := fetchGoogleUserInfo(r.Context(), s.endpoints, creds.AccessToken); uErr == nil {
		if email != "" {
			creds.AccountEmail = email
		}
		if name != "" {
			creds.AccountName = name
		}
	}

	s.mu.Lock()
	if s.closed || s.state != "pending" {
		s.mu.Unlock()
		http.Error(w, "Authorization cancelled or expired", http.StatusConflict)
		return
	}
	err = s.store.saveIfCurrent(initial, creds)
	if err == nil {
		s.state = "connected"
	}
	s.mu.Unlock()
	if err != nil {
		s.finish("error", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprintf(w, oauthErrorHTML, html.EscapeString(err.Error()))
		return
	}

	s.finish("connected", "")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, oauthSuccessHTML)
}

type googleTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
}

func exchangeGoogleAuthCode(ctx context.Context, ep GoogleOAuthEndpoints, creds GoogleCredentials, code, redirectURI, codeVerifier string) (googleTokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", strings.TrimSpace(creds.ClientID))
	if strings.TrimSpace(creds.ClientSecret) != "" {
		form.Set("client_secret", strings.TrimSpace(creds.ClientSecret))
	}
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", codeVerifier)

	return postGoogleTokenForm(ctx, ep, form)
}

func refreshGoogleAccessToken(ctx context.Context, ep GoogleOAuthEndpoints, creds GoogleCredentials) (googleTokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", strings.TrimSpace(creds.ClientID))
	if strings.TrimSpace(creds.ClientSecret) != "" {
		form.Set("client_secret", strings.TrimSpace(creds.ClientSecret))
	}
	form.Set("refresh_token", strings.TrimSpace(creds.RefreshToken))

	return postGoogleTokenForm(ctx, ep, form)
}

// Provider descriptions and callback parameters are untrusted. Only return
// known codes through the browser, HTTP status, and MCP error surfaces.
func googleOAuthFailure(code string, status int) string {
	switch code {
	case "access_denied", "invalid_client", "invalid_grant", "invalid_request", "invalid_scope", "redirect_uri_mismatch", "unauthorized_client", "unsupported_grant_type", "temporarily_unavailable", "server_error":
		return code
	}
	return fmt.Sprintf("HTTP %d", status)
}

func postGoogleTokenForm(ctx context.Context, ep GoogleOAuthEndpoints, form url.Values) (googleTokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return googleTokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := ep.HTTPClient.Do(req)
	if err != nil {
		return googleTokenResponse{}, fmt.Errorf("google token request: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var out googleTokenResponse
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := googleOAuthFailure(out.Error, resp.StatusCode)
		return googleTokenResponse{}, fmt.Errorf("google token exchange failed: %s", msg)
	}
	if strings.TrimSpace(out.AccessToken) == "" {
		return googleTokenResponse{}, errors.New("google token response missing access_token")
	}
	return out, nil
}

func fetchGoogleUserInfo(ctx context.Context, ep GoogleOAuthEndpoints, accessToken string) (email, name string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep.UserInfoURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := ep.HTTPClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("userinfo HTTP %d", resp.StatusCode)
	}
	var out struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&out); err != nil {
		return "", "", err
	}
	return strings.TrimSpace(out.Email), strings.TrimSpace(out.Name), nil
}

// EnsureValidGoogleToken returns valid Google credentials, automatically refreshing the access_token
// using refresh_token if it is missing or expires within 2 minutes, and persists the refreshed token.
func EnsureValidGoogleToken(ctx context.Context, store *GoogleSecretStore, endpoints ...GoogleOAuthEndpoints) (GoogleCredentials, error) {
	if store == nil {
		store = &GoogleSecretStore{}
	}
	creds, ok, err := store.Load()
	if err != nil {
		return GoogleCredentials{}, err
	}
	if !ok || !creds.IsConnected() {
		return GoogleCredentials{}, errors.New("Google Photos is not connected")
	}
	if strings.TrimSpace(creds.AccessToken) != "" {
		if creds.Expiry.IsZero() && strings.TrimSpace(creds.RefreshToken) == "" {
			return creds, nil
		}
		if !creds.Expiry.IsZero() && time.Until(creds.Expiry) > 2*time.Minute {
			return creds, nil
		}
	}
	if strings.TrimSpace(creds.RefreshToken) == "" {
		if strings.TrimSpace(creds.AccessToken) != "" && (creds.Expiry.IsZero() || time.Until(creds.Expiry) > 0) {
			return creds, nil
		}
		return GoogleCredentials{}, errors.New("Google Photos token expired and no refresh token is available; please reconnect")
	}

	var ep GoogleOAuthEndpoints
	if len(endpoints) > 0 {
		ep = endpoints[0]
	}
	ep = ep.withDefaults()

	before := creds
	tokRes, err := refreshGoogleAccessToken(ctx, ep, creds)
	if err != nil {
		return GoogleCredentials{}, err
	}
	creds.AccessToken = tokRes.AccessToken
	if tokRes.RefreshToken != "" {
		creds.RefreshToken = tokRes.RefreshToken
	}
	if tokRes.ExpiresIn > 0 {
		creds.Expiry = time.Now().UTC().Add(time.Duration(tokRes.ExpiresIn) * time.Second)
	}
	if strings.TrimSpace(tokRes.Scope) != "" {
		creds.Scopes = strings.Fields(tokRes.Scope)
	}
	if err := store.saveIfCurrent(before, creds); err != nil {
		return GoogleCredentials{}, err
	}
	return creds, nil
}

const oauthSuccessHTML = `<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8"><title>RollMori · 授权成功</title>
<style>body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#f5f5f7;color:#1d1d1f}.card{background:#fff;padding:32px 36px;border-radius:16px;box-shadow:0 8px 30px rgba(0,0,0,.08);text-align:center;max-width:420px}h1{font-size:20px;margin:0 0 10px}p{font-size:14px;color:#555;margin:0;line-height:1.6}</style>
</head>
<body><div class="card"><h1>授权成功，请返回 RollMori 桌面应用</h1><p>您可以安全关闭此浏览器标签页，RollMori 将自动更新 Google Photos 连接状态。</p></div></body>
</html>`

const oauthErrorHTML = `<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8"><title>RollMori · 授权未完成</title>
<style>body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#f5f5f7;color:#1d1d1f}.card{background:#fff;padding:32px 36px;border-radius:16px;box-shadow:0 8px 30px rgba(0,0,0,.08);text-align:center;max-width:440px}h1{font-size:20px;margin:0 0 10px;color:#c62828}p{font-size:14px;color:#555;margin:0;line-height:1.6}</style>
</head>
<body><div class="card"><h1>Google Photos 授权未完成</h1><p>%s</p></div></body>
</html>`
