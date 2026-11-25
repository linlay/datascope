package management

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

const oidcSecretEnv = "DATASCOPE_AUTH_OIDC_CLIENT_SECRET"

// PlatformOIDCConfig adds an optional console login alongside the existing
// platform policy. Client credentials stay in the admin-api environment.
type PlatformOIDCConfig struct {
	Revision      int    `json:"revision"`
	Enabled       bool   `json:"enabled"`
	Issuer        string `json:"issuer,omitempty"`
	ClientID      string `json:"client_id,omitempty"`
	UsernameClaim string `json:"username_claim,omitempty"`
	AuthorizeURL  string `json:"authorize_url,omitempty"`
	TokenURL      string `json:"token_url,omitempty"`
	PublicJWK     string `json:"public_jwk,omitempty"`
}

func (s *Store) PlatformOIDC(ctx context.Context) (PlatformOIDCConfig, error) {
	var config PlatformOIDCConfig
	var raw string
	err := s.DB.QueryRowContext(ctx, "SELECT CONFIG_JSON_ FROM PLATFORM_OIDC_SETTING WHERE ID_=1").Scan(&raw)
	if err != nil {
		return config, err
	}
	err = json.Unmarshal([]byte(raw), &config)
	return config, err
}

func (s *Store) SavePlatformOIDC(ctx context.Context, cfg PlatformOIDCConfig) error {
	if err := cfg.validate(); err != nil {
		return err
	}
	previous := cfg.Revision
	cfg.Revision++
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.Change(ctx, "oidc.save", "", map[string]any{"enabled": cfg.Enabled, "revision": cfg.Revision}, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "UPDATE PLATFORM_OIDC_SETTING SET CONFIG_JSON_=?, REVISION_=? WHERE ID_=1 AND REVISION_=?", string(raw), cfg.Revision, previous)
		if err != nil {
			return err
		}
		updated, err := result.RowsAffected()
		if err == nil && updated != 1 {
			return errors.New("OIDC 配置已变更，请重新打开后重试")
		}
		return err
	})
}

func (c PlatformOIDCConfig) pinnedKey() (*oneIDKey, error) {
	var key oneIDKey
	decoder := json.NewDecoder(strings.NewReader(c.PublicJWK))
	// Reject private key material before the configuration can be persisted.
	decoder.DisallowUnknownFields()
	if len(c.PublicJWK) > 16<<10 || decoder.Decode(&key) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("请输入只含 RSA 公钥字段的 JWK")
	}
	if _, err := key.rsaKey(); err != nil {
		return nil, errors.New("OIDC 需要有效的 RS256 签名公钥")
	}
	return &key, nil
}

func (c PlatformOIDCConfig) validate() error {
	if c.PublicJWK != "" {
		if _, err := c.pinnedKey(); err != nil {
			return err
		}
	}
	if !c.Enabled {
		return nil
	}
	if !authURL(c.Issuer) || strings.ContainsAny(c.Issuer, "?#") || strings.TrimSpace(c.ClientID) == "" {
		return errors.New("OIDC 需要有效的 Issuer 和 Client ID，地址使用 HTTPS 或本机回环 HTTP")
	}
	if c.AuthorizeURL != "" || c.TokenURL != "" || c.PublicJWK != "" {
		if !authURL(c.AuthorizeURL) || !authURL(c.TokenURL) || c.PublicJWK == "" {
			return errors.New("手动配置 OIDC 时请同时填写授权地址、令牌地址和 RSA 公钥 JWK")
		}
	}
	return nil
}

type OIDCEndpoints struct {
	Issuer       string   `json:"issuer"`
	AuthorizeURL string   `json:"authorization_endpoint"`
	TokenURL     string   `json:"token_endpoint"`
	JWKSURL      string   `json:"jwks_uri"`
	AuthMethods  []string `json:"token_endpoint_auth_methods_supported"`
}

// Do not follow redirects from discovery or token endpoints with credentials.
var oidcHTTP = &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func oidcJSON(req *http.Request, target any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := oidcHTTP.Do(req)
	if err != nil {
		return ErrDenied
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ErrDenied
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 || json.Unmarshal(body, target) != nil {
		return ErrDenied
	}
	return nil
}

func (c PlatformOIDCConfig) Endpoints(ctx context.Context) (OIDCEndpoints, error) {
	if os.Getenv(oidcSecretEnv) == "" {
		return OIDCEndpoints{}, errors.New("请为管理 API 配置 " + oidcSecretEnv)
	}
	if c.PublicJWK != "" {
		return OIDCEndpoints{Issuer: c.Issuer, AuthorizeURL: c.AuthorizeURL, TokenURL: c.TokenURL, AuthMethods: []string{"client_secret_post"}}, nil
	}
	var ep OIDCEndpoints
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.Issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil || oidcJSON(req, &ep) != nil || ep.Issuer != c.Issuer || !authURL(ep.AuthorizeURL) || !authURL(ep.TokenURL) || !authURL(ep.JWKSURL) {
		return OIDCEndpoints{}, errors.New("无法从配置的 Issuer 获取有效的 OIDC 发现信息")
	}
	if len(ep.AuthMethods) > 0 && !slices.Contains(ep.AuthMethods, "client_secret_basic") && !slices.Contains(ep.AuthMethods, "client_secret_post") {
		return OIDCEndpoints{}, errors.New("OIDC 提供方需要支持 client_secret_basic 或 client_secret_post")
	}
	return ep, nil
}

// Exchange verifies the ID token and returns the single trusted claim used
// for an exact local account lookup. Upstream tokens are never persisted.
func (c PlatformOIDCConfig) Exchange(ctx context.Context, ep OIDCEndpoints, code, verifier, redirect, nonce string) (string, error) {
	secret := os.Getenv(oidcSecretEnv)
	if code == "" || nonce == "" || secret == "" {
		return "", ErrDenied
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect}}
	basic := len(ep.AuthMethods) == 0 || slices.Contains(ep.AuthMethods, "client_secret_basic")
	if !basic {
		form.Set("client_id", c.ClientID)
		form.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", ErrDenied
	}
	if basic {
		req.SetBasicAuth(url.QueryEscape(c.ClientID), url.QueryEscape(secret))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var response struct {
		IDToken string `json:"id_token"`
	}
	if err := oidcJSON(req, &response); err != nil {
		return "", err
	}
	var pinned *oneIDKey
	if c.PublicJWK != "" {
		pinned, err = c.pinnedKey()
		if err != nil {
			return "", err
		}
	}
	claims, err := verifyIDToken(ctx, AuthProvider{Issuer: c.Issuer, Audience: c.ClientID, JWKSURL: ep.JWKSURL}, response.IDToken, pinned)
	if err != nil || claims["nonce"] != nonce || claims["iat"] == nil {
		return "", ErrDenied
	}
	if azp, ok := claims["azp"]; ok && azp != c.ClientID {
		return "", ErrDenied
	}
	sub, ok := claims["sub"].(string)
	if !ok || sub == "" {
		return "", ErrDenied
	}
	if c.UsernameClaim == "" {
		return sub, nil
	}
	username := claimString(claims[c.UsernameClaim])
	if username == "" {
		return "", ErrDenied
	}
	return username, nil
}
