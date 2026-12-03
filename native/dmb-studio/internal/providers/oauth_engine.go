package providers

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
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

	"deepmodebot/dmb-studio/internal/store"
)

// OAuthSession tracks an interactive browser OAuth or RFC 8628 device-code login flow.
type OAuthSession struct {
	SessionID    string    `json:"session_id"`
	ProviderID   string    `json:"provider_id"`
	ProviderName string    `json:"provider_name"`
	FlowKind     string    `json:"flow_kind"` // "oauth-code" | "device-code"
	AuthURL      string    `json:"auth_url"`
	UserCode     string    `json:"user_code,omitempty"`
	Instructions string    `json:"instructions,omitempty"`
	Status       string    `json:"status"` // "pending" | "complete" | "error"
	Error        string    `json:"error,omitempty"`
	CreatedAt    time.Time `json:"created_at"`

	state       string
	verifier    string
	redirectURI string
	cancel      context.CancelFunc
	srv         *http.Server
}

// OAuthManager coordinates active interactive OAuth / device-code flows (usable from CLI & Studio UI).
type OAuthManager struct {
	pool     *Pool
	mu       sync.Mutex
	sessions map[string]*OAuthSession
}

func NewOAuthManager(pool *Pool) *OAuthManager {
	return &OAuthManager{
		pool:     pool,
		sessions: make(map[string]*OAuthSession),
	}
}

func (m *OAuthManager) Get(id string) (*OAuthSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok || s == nil {
		return nil, false
	}
	cp := *s
	cp.cancel = nil
	cp.srv = nil
	return &cp, true
}

func (m *OAuthManager) pruneSessionsLocked() error {
	cutoff := time.Now().UTC().Add(-15 * time.Minute)
	active := 0
	for id, s := range m.sessions {
		if s.CreatedAt.Before(cutoff) {
			if s.cancel != nil {
				s.cancel()
			}
			if s.srv != nil {
				_ = s.srv.Close()
			}
			delete(m.sessions, id)
			continue
		}
		if s.Status == "pending" {
			active++
		}
	}
	if active >= 32 {
		return errors.New("too many concurrent pending oauth sessions")
	}
	return nil
}

func generatePKCE() (verifier, challenge string) {
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	verifier = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

func randomHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// StartLogin launches a declarative oauth-code or device-code login for any provider in catalog.json.
func (m *OAuthManager) StartLogin(ctx context.Context, providerID string) (*OAuthSession, error) {
	rule, ok := m.pool.Registry.ByID[providerID]
	if !ok {
		return nil, fmt.Errorf("unknown provider %q", providerID)
	}
	if rule.Login == nil {
		return nil, fmt.Errorf("provider %q has no login flow configured", providerID)
	}
	switch rule.Login.Kind {
	case "oauth-code":
		return m.startOAuthCode(rule)
	case "device-code":
		return m.startDeviceCode(ctx, rule)
	default:
		return nil, fmt.Errorf("provider %q uses login kind %q (use API key or native CLI login)", providerID, rule.Login.Kind)
	}
}

func (m *OAuthManager) startOAuthCode(rule AuthProviderRule) (*OAuthSession, error) {
	lr := rule.Login
	clientID := lr.ClientID.Resolve()
	authURLStr := lr.AuthorizeURL.Resolve()
	if clientID == "" || authURLStr == "" {
		return nil, fmt.Errorf("provider %q missing clientId or authorizeUrl", rule.ID)
	}
	verifier, challenge := generatePKCE()
	state := randomHex(16)

	cbHost := "127.0.0.1"
	cbPort := 0
	cbPath := "/callback"
	redirectURI := ""
	portFallback := true
	if lr.Callback != nil {
		if lr.Callback.Hostname != "" {
			cbHost = lr.Callback.Hostname
		}
		if lr.Callback.Port > 0 {
			cbPort = lr.Callback.Port
		}
		if lr.Callback.Path != "" {
			cbPath = lr.Callback.Path
		}
		if lr.Callback.PortFallback != nil {
			portFallback = *lr.Callback.PortFallback
		}
		if lr.Callback.RedirectURI != nil {
			redirectURI = lr.Callback.RedirectURI.Resolve()
		}
	}

	var ln net.Listener
	var err error
	if lr.Callback == nil || !lr.Callback.ManualOnly {
		addr := fmt.Sprintf("%s:%d", cbHost, cbPort)
		ln, err = net.Listen("tcp", addr)
		if err != nil && portFallback {
			ln, err = net.Listen("tcp", fmt.Sprintf("%s:0", cbHost))
		}
		if err != nil && redirectURI == "" {
			return nil, fmt.Errorf("bind oauth callback listener on %s: %w", addr, err)
		}
	}
	if redirectURI == "" && ln != nil {
		tcpAddr := ln.Addr().(*net.TCPAddr)
		hostForURI := cbHost
		if hostForURI == "127.0.0.1" && lr.Callback != nil && lr.Callback.Hostname == "" {
			hostForURI = "localhost"
		}
		redirectURI = fmt.Sprintf("http://%s:%d%s", hostForURI, tcpAddr.Port, cbPath)
	}

	u, err := url.Parse(authURLStr)
	if err != nil {
		if ln != nil {
			_ = ln.Close()
		}
		return nil, err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	if redirectURI != "" {
		q.Set("redirect_uri", redirectURI)
	}
	if len(lr.Scopes) > 0 {
		sep := lr.ScopeSeparator
		if sep == "" {
			sep = " "
		}
		q.Set("scope", strings.Join(lr.Scopes, sep))
	}
	if lr.PKCE {
		q.Set("code_challenge", challenge)
		q.Set("code_challenge_method", "S256")
	}
	q.Set("state", state)
	for k, v := range lr.AuthorizeParams {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()

	flowCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	sess := &OAuthSession{
		SessionID:    randomHex(12),
		ProviderID:   rule.ID,
		ProviderName: rule.Name,
		FlowKind:     "oauth-code",
		AuthURL:      u.String(),
		Instructions: lr.Instructions,
		Status:       "pending",
		CreatedAt:    time.Now().UTC(),
		state:        state,
		verifier:     verifier,
		redirectURI:  redirectURI,
		cancel:       cancel,
	}

	m.mu.Lock()
	if err := m.pruneSessionsLocked(); err != nil {
		m.mu.Unlock()
		cancel()
		if ln != nil {
			_ = ln.Close()
		}
		return nil, err
	}
	m.sessions[sess.SessionID] = sess
	cp := *sess
	cp.cancel = nil
	cp.srv = nil
	m.mu.Unlock()

	if ln != nil {
		mux := http.NewServeMux()
		mux.HandleFunc(cbPath, func(w http.ResponseWriter, r *http.Request) {
			code := r.URL.Query().Get("code")
			gotState := r.URL.Query().Get("state")
			if errParam := r.URL.Query().Get("error"); errParam != "" {
				m.failSession(sess, fmt.Sprintf("oauth error: %s %s", errParam, r.URL.Query().Get("error_description")))
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, "Deepmode OAuth failed. You may close this window.")
				return
			}
			if code == "" || gotState == "" || subtle.ConstantTimeCompare([]byte(gotState), []byte(sess.state)) != 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, "Invalid or mismatched OAuth callback state.")
				return
			}
			if err := m.exchangeCode(flowCtx, rule, sess, code); err != nil {
				m.failSession(sess, err.Error())
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = fmt.Fprintf(w, "Token exchange failed: %v", err)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html><body style='font-family:sans-serif;background:#0d1117;color:#e6edf3;padding:2rem'><h2>Connected to Deepmode Studio</h2><p>You can close this tab and return to Deepmode Studio.</p></body></html>")
		})
		srv := &http.Server{Handler: mux}
		sess.srv = srv
		go func() {
			_ = srv.Serve(ln)
		}()
		go func() {
			<-flowCtx.Done()
			_ = srv.Close()
		}()
	}
	return &cp, nil
}

// CompleteManualCode lets a headless/SSH user paste a redirect URL or raw authorization code.
func (m *OAuthManager) CompleteManualCode(ctx context.Context, sessionID, pasted string) error {
	m.mu.Lock()
	sess, ok := m.sessions[sessionID]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("oauth session %q not found", sessionID)
	}
	rule := m.pool.Registry.ByID[sess.ProviderID]
	code := strings.TrimSpace(pasted)
	if strings.Contains(code, "://") {
		if u, err := url.Parse(code); err == nil {
			if st := u.Query().Get("state"); st != "" && sess.state != "" && subtle.ConstantTimeCompare([]byte(st), []byte(sess.state)) != 1 {
				return errors.New("oauth state mismatch in pasted redirect URL")
			}
			if c := u.Query().Get("code"); c != "" {
				code = c
			}
		}
	}
	if i := strings.Index(code, "#"); i > 0 {
		code = code[:i]
	}
	return m.exchangeCode(ctx, rule, sess, code)
}

func (m *OAuthManager) exchangeCode(ctx context.Context, rule AuthProviderRule, sess *OAuthSession, code string) error {
	lr := rule.Login
	if lr.Token == nil || lr.Token.URL == nil {
		return errors.New("missing token endpoint in provider rule")
	}
	vars := map[string]string{
		"code":          code,
		"state":         sess.state,
		"code_verifier": sess.verifier,
		"redirect_uri":  sess.redirectURI,
		"client_id":     lr.ClientID.Resolve(),
		"client_secret": lr.ClientSecret.Resolve(),
		"base":          strings.TrimRight(lr.BaseURL.Resolve(), "/"),
	}
	params := map[string]string{
		"grant_type":   "authorization_code",
		"code":         code,
		"client_id":    vars["client_id"],
		"redirect_uri": sess.redirectURI,
	}
	if vars["client_secret"] != "" {
		params["client_secret"] = vars["client_secret"]
	}
	if lr.PKCE {
		params["code_verifier"] = sess.verifier
	}
	for k, v := range lr.Token.Params {
		params[k] = applyTemplate(v, vars)
	}

	bodyMap, err := m.pool.postTokenRequest(ctx, lr.Token, params, vars)
	if err != nil {
		return err
	}
	cred := mapCredentialJSON(lr.Credential, bodyMap, CredentialData{Type: "oauth"})
	if lr.Userinfo != nil && lr.Userinfo.URL != "" && cred.Access != "" && cred.Email == "" {
		if email := m.pool.fetchUserinfoEmail(ctx, lr.Userinfo.URL, lr.Userinfo.Email, cred.Access); email != "" {
			cred.Email = email
		}
	}
	targetProvider := rule.ID
	if rule.StoreCredentialsAs != "" {
		targetProvider = rule.StoreCredentialsAs
	}
	if err := m.persistCredential(ctx, targetProvider, "oauth", cred); err != nil {
		return err
	}
	m.mu.Lock()
	sess.Status = "complete"
	srv := sess.srv
	sess.srv = nil
	cancel := sess.cancel
	m.mu.Unlock()
	if srv != nil || cancel != nil {
		go func() {
			time.Sleep(300 * time.Millisecond)
			if srv != nil {
				_ = srv.Close()
			}
			if cancel != nil {
				cancel()
			}
		}()
	}
	return nil
}

func (m *OAuthManager) startDeviceCode(ctx context.Context, rule AuthProviderRule) (*OAuthSession, error) {
	lr := rule.Login
	if lr.Device == nil || lr.Token == nil {
		return nil, fmt.Errorf("provider %q missing device/token spec", rule.ID)
	}
	vars := map[string]string{
		"client_id": lr.ClientID.Resolve(),
		"base":      strings.TrimRight(lr.BaseURL.Resolve(), "/"),
		"scope":     strings.Join(lr.Scopes, " "),
	}
	params := map[string]string{"client_id": vars["client_id"]}
	if vars["scope"] != "" {
		params["scope"] = vars["scope"]
	}
	respMap, err := m.pool.postTokenRequest(ctx, lr.Device, params, vars)
	if err != nil {
		return nil, err
	}
	userCodePath := "user_code"
	devCodePath := "device_code"
	uriPath := "verification_uri"
	uriCompletePath := "verification_uri_complete"
	intervalPath := "interval"
	if lr.Response != nil {
		if lr.Response.UserCode != "" {
			userCodePath = lr.Response.UserCode
		}
		if lr.Response.DeviceCode != "" {
			devCodePath = lr.Response.DeviceCode
		}
		if lr.Response.VerificationURI != "" {
			uriPath = lr.Response.VerificationURI
		}
		if lr.Response.VerificationURIComplete != "" {
			uriCompletePath = lr.Response.VerificationURIComplete
		}
		if lr.Response.Interval != "" {
			intervalPath = lr.Response.Interval
		}
	}
	userCode := jsonStringPath(respMap, userCodePath)
	deviceCode := jsonStringPath(respMap, devCodePath)
	verifyURI := jsonStringPath(respMap, uriCompletePath)
	if verifyURI == "" {
		verifyURI = jsonStringPath(respMap, uriPath)
	}
	intervalSec := int(jsonFloatPath(respMap, intervalPath))
	if intervalSec < 2 {
		intervalSec = 5
	}

	flowCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	sess := &OAuthSession{
		SessionID:    randomHex(12),
		ProviderID:   rule.ID,
		ProviderName: rule.Name,
		FlowKind:     "device-code",
		AuthURL:      verifyURI,
		UserCode:     userCode,
		Instructions: applyTemplate(lr.Instructions, map[string]string{"user_code": userCode}),
		Status:       "pending",
		CreatedAt:    time.Now().UTC(),
		cancel:       cancel,
	}
	m.mu.Lock()
	if err := m.pruneSessionsLocked(); err != nil {
		m.mu.Unlock()
		cancel()
		return nil, err
	}
	m.sessions[sess.SessionID] = sess
	cp := *sess
	cp.cancel = nil
	m.mu.Unlock()

	go func() {
		defer cancel()
		ticker := time.NewTicker(time.Duration(intervalSec) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-flowCtx.Done():
				m.failSession(sess, "device authorization timed out")
				return
			case <-ticker.C:
				pollVars := map[string]string{
					"client_id":   vars["client_id"],
					"base":        vars["base"],
					"device_code": deviceCode,
				}
				pollParams := map[string]string{
					"grant_type":  "urn:ietf:params:oauth:grant-type:device_code",
					"client_id":   vars["client_id"],
					"device_code": deviceCode,
				}
				body, err := m.pool.postTokenRequest(flowCtx, lr.Token, pollParams, pollVars)
				if err != nil {
					if strings.Contains(err.Error(), "slow_down") {
						intervalSec += 5
						ticker.Reset(time.Duration(intervalSec) * time.Second)
						continue
					}
					if strings.Contains(err.Error(), "authorization_pending") {
						continue
					}
					m.failSession(sess, err.Error())
					return
				}
				if errCode := jsonStringPath(body, "error"); errCode != "" {
					if errCode == "slow_down" {
						intervalSec += 5
						ticker.Reset(time.Duration(intervalSec) * time.Second)
						continue
					}
					if errCode == "authorization_pending" {
						continue
					}
					m.failSession(sess, errCode)
					return
				}
				cred := mapCredentialJSON(lr.Credential, body, CredentialData{Type: "oauth"})
				target := rule.ID
				if rule.StoreCredentialsAs != "" {
					target = rule.StoreCredentialsAs
				}
				if err := m.persistCredential(flowCtx, target, "oauth", cred); err != nil {
					m.failSession(sess, err.Error())
					return
				}
				m.mu.Lock()
				sess.Status = "complete"
				m.mu.Unlock()
				return
			}
		}
	}()

	return &cp, nil
}

// SaveAPIKey stores a direct API key credential in Studio's local SQLite credential table.
func (m *OAuthManager) SaveAPIKey(ctx context.Context, providerID, apiKey string) error {
	if strings.TrimSpace(apiKey) == "" {
		return errors.New("api_key is required")
	}
	return m.persistCredential(ctx, providerID, "api_key", CredentialData{
		Type: "api_key",
		Key:  strings.TrimSpace(apiKey),
	})
}

func (m *OAuthManager) persistCredential(ctx context.Context, providerID, credType string, cred CredentialData) error {
	if m.pool.StudioDB == nil {
		return errors.New("studio database unavailable")
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	identity := cred.Email
	if identity == "" {
		identity = cred.AccountID
	}
	return m.pool.StudioDB.SaveLocalCredential(ctx, &store.LocalCredential{
		Provider:       providerID,
		CredentialType: credType,
		Data:           raw,
		IdentityKey:    identity,
	})
}

func (m *OAuthManager) failSession(sess *OAuthSession, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess.Status == "pending" {
		sess.Status = "error"
		sess.Error = msg
	}
	if sess.srv != nil {
		_ = sess.srv.Close()
	}
	if sess.cancel != nil {
		sess.cancel()
	}
}

// RefreshOAuth refreshes an OAuth grant using the provider's compiled refresh rule.
func (p *Pool) RefreshOAuth(ctx context.Context, providerID string, cur CredentialData, reason string) (CredentialData, error) {
	rule, ok := p.Registry.ByID[providerID]
	if !ok || rule.Refresh == nil || rule.Refresh.Token == nil {
		return cur, fmt.Errorf("provider %q has no declarative token refresh rule", providerID)
	}
	if cur.Refresh == "" {
		return cur, fmt.Errorf("provider %q missing refresh_token", providerID)
	}
	clientID := ""
	clientSecret := ""
	base := ""
	if rule.Login != nil {
		clientID = rule.Login.ClientID.Resolve()
		clientSecret = rule.Login.ClientSecret.Resolve()
		base = strings.TrimRight(rule.Login.BaseURL.Resolve(), "/")
	}
	if reason == "" {
		reason = "proactive_expiry"
	}
	vars := map[string]string{
		"refresh_token":           cur.Refresh,
		"client_id":               clientID,
		"client_secret":           clientSecret,
		"base":                    base,
		"refresh_reason":          reason,
		"claude_code_sdk_version": "1.0.0",
	}
	params := map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": cur.Refresh,
	}
	if clientID != "" {
		params["client_id"] = clientID
	}
	if clientSecret != "" {
		params["client_secret"] = clientSecret
	}
	if cur.ActiveOrganizationID != "" {
		params["organization_id"] = cur.ActiveOrganizationID
	}
	for k, v := range rule.Refresh.Token.Params {
		params[k] = applyTemplate(v, vars)
	}
	bodyMap, err := p.postTokenRequest(ctx, rule.Refresh.Token, params, vars)
	if err != nil {
		return cur, err
	}
	return mapCredentialJSON(rule.Refresh.Credential, bodyMap, cur), nil
}

func (p *Pool) postTokenRequest(ctx context.Context, spec *TokenRequestSpec, params, vars map[string]string) (map[string]any, error) {
	rawURL := applyTemplate(spec.URL.Resolve(), vars)
	var bodyReader io.Reader
	contentType := "application/x-www-form-urlencoded"
	if spec.Body == "json" {
		b, _ := json.Marshal(params)
		bodyReader = bytes.NewReader(b)
		contentType = "application/json"
	} else {
		form := url.Values{}
		for k, v := range params {
			if v != "" {
				form.Set(k, v)
			}
		}
		bodyReader = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	for k, v := range spec.Headers {
		req.Header.Set(k, applyTemplate(v, vars))
	}
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parsed, fmt.Errorf("token endpoint %s returned %d: %s", rawURL, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return parsed, nil
}

func (p *Pool) fetchUserinfoEmail(ctx context.Context, rawURL, emailPath, accessToken string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var parsed map[string]any
	if json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(&parsed) != nil {
		return ""
	}
	if emailPath == "" {
		emailPath = "email"
	}
	return jsonStringPath(parsed, emailPath)
}

func applyTemplate(tpl string, vars map[string]string) string {
	out := tpl
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{"+k+"}", v)
	}
	return out
}

func jsonPathValue(obj map[string]any, dotted string) any {
	if obj == nil || dotted == "" {
		return nil
	}
	var cur any = obj
	for _, seg := range strings.Split(dotted, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[seg]
	}
	return cur
}

func jsonStringPath(obj map[string]any, dotted string) string {
	if v, ok := jsonPathValue(obj, dotted).(string); ok {
		return v
	}
	return ""
}

func jsonFloatPath(obj map[string]any, dotted string) float64 {
	if v, ok := jsonPathValue(obj, dotted).(float64); ok {
		return v
	}
	return 0
}

func resolveSelector(sel *FieldSelector, body map[string]any, fallbackPath string) string {
	if sel != nil {
		if sel.Literal != "" {
			return sel.Literal
		}
		if sel.Path != "" {
			if v := jsonStringPath(body, sel.Path); v != "" {
				return v
			}
		}
	}
	if fallbackPath != "" {
		return jsonStringPath(body, fallbackPath)
	}
	return ""
}

func mapCredentialJSON(spec *CredentialMapping, body map[string]any, prev CredentialData) CredentialData {
	out := prev
	out.Type = "oauth"
	if spec == nil {
		spec = &CredentialMapping{}
	}
	if v := resolveSelector(spec.Access, body, "access_token"); v != "" {
		out.Access = v
	}
	if v := resolveSelector(spec.Refresh, body, "refresh_token"); v != "" {
		out.Refresh = v
	}
	if v := resolveSelector(spec.AccountID, body, ""); v != "" {
		out.AccountID = v
	}
	if v := resolveSelector(spec.Email, body, ""); v != "" {
		out.Email = v
	}
	if v := resolveSelector(spec.OrgID, body, ""); v != "" {
		out.OrganizationID = v
	}
	if v := resolveSelector(spec.OrgName, body, ""); v != "" {
		out.OrganizationName = v
	}
	if v := resolveSelector(spec.EnterpriseURL, body, ""); v != "" {
		out.EnterpriseURL = v
	}
	expPath := "expires_in"
	var skewMs int64 = 60_000
	if spec.Expires != nil {
		if spec.Expires.Mode == "never" {
			return out
		}
		if spec.Expires.Path != "" {
			expPath = spec.Expires.Path
		}
		skewMs = spec.Expires.SkewMs
	}
	if sec := jsonFloatPath(body, expPath); sec > 0 {
		out.Expires = time.Now().UnixMilli() + int64(sec*1000) - skewMs
	}
	return out
}
