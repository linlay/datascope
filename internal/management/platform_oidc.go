package management

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

const oidcSecretEnv = "DATASCOPE_AUTH_OIDC_CLIENT_SECRET"

var ErrOIDCUsername = errors.New("OIDC ID Token 中缺少有效的平台用户名字段，请核对账号映射")

// PlatformOIDCConfig adds an optional console login alongside the existing
// platform policy. Client credentials stay in the admin-api environment.
type PlatformOIDCConfig struct {
	Revision        int    `json:"revision"`
	Enabled         bool   `json:"enabled"`
	AutoCreateUsers bool   `json:"auto_create_users"`
	Issuer          string `json:"issuer,omitempty"`
	ClientID        string `json:"client_id,omitempty"`
	TokenAuthMethod string `json:"token_endpoint_auth_method,omitempty"`
	UsernameClaim   string `json:"username_claim,omitempty"`
	AuthorizeURL    string `json:"authorize_url,omitempty"`
	TokenURL        string `json:"token_url,omitempty"`
	PublicJWK       string `json:"public_jwk,omitempty"`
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
	return s.Change(ctx, "oidc.save", "", map[string]any{"enabled": cfg.Enabled, "auto_create_users": cfg.AutoCreateUsers, "revision": cfg.Revision}, func(tx *sql.Tx) error {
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
	if c.TokenAuthMethod != "" && c.TokenAuthMethod != "client_secret_basic" && c.TokenAuthMethod != "client_secret_post" {
		return errors.New("不支持的 OIDC 令牌端点客户端认证方式")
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
	authMethod   string
}

// Do not follow redirects from discovery or token endpoints with credentials.
var oidcHTTP = &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// All errors from here through Exchange are safe for the callback page and
// logs. A transport error or upstream response body may contain credentials.
func oidcJSON(req *http.Request, target any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := oidcHTTP.Do(req)
	if err != nil {
		var certificateError *tls.CertificateVerificationError
		if errors.As(err, &certificateError) {
			return errors.New("管理 API 无法验证身份提供方的 TLS 证书")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("管理 API 请求身份提供方超时")
		}
		return errors.New("管理 API 无法连接身份提供方")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 {
		return fmt.Errorf("HTTP %d，无法读取有效响应", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		var rejected struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &rejected)
		return oidcResponseError(resp.StatusCode, rejected.Error)
	}
	if json.Unmarshal(body, target) != nil {
		return errors.New("HTTP 200，响应不是预期的 JSON 对象")
	}
	return nil
}

func oidcResponseError(status int, code string) error {
	switch code {
	case "invalid_client", "invalid_grant", "invalid_request", "unauthorized_client", "unsupported_grant_type", "invalid_scope", "server_error", "temporarily_unavailable":
		return fmt.Errorf("HTTP %d（%s）", status, code)
	default:
		return fmt.Errorf("HTTP %d，身份提供方拒绝了请求", status)
	}
}

func (c PlatformOIDCConfig) Endpoints(ctx context.Context) (OIDCEndpoints, error) {
	if os.Getenv(oidcSecretEnv) == "" {
		return OIDCEndpoints{}, errors.New("请为管理 API 配置 " + oidcSecretEnv)
	}
	if c.PublicJWK != "" {
		method := c.TokenAuthMethod
		if method == "" {
			method = "client_secret_post"
		}
		return OIDCEndpoints{Issuer: c.Issuer, AuthorizeURL: c.AuthorizeURL, TokenURL: c.TokenURL, authMethod: method}, nil
	}
	var ep OIDCEndpoints
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.Issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil || oidcJSON(req, &ep) != nil || ep.Issuer != c.Issuer || !authURL(ep.AuthorizeURL) || !authURL(ep.TokenURL) || !authURL(ep.JWKSURL) {
		return OIDCEndpoints{}, errors.New("无法从配置的 Issuer 获取有效的 OIDC 发现信息")
	}
	ep.authMethod = c.TokenAuthMethod
	if ep.authMethod == "" {
		ep.authMethod = "client_secret_basic"
		if len(ep.AuthMethods) > 0 && !slices.Contains(ep.AuthMethods, ep.authMethod) {
			ep.authMethod = "client_secret_post"
		}
	}
	if len(ep.AuthMethods) > 0 && !slices.Contains(ep.AuthMethods, ep.authMethod) {
		return OIDCEndpoints{}, errors.New("OIDC 提供方公布的令牌端点认证方式与客户端配置不匹配")
	}
	return ep, nil
}

type oidcIdentity struct {
	IDToken                         string `json:"-"`
	AccessToken                     string `json:"-"`
	issuer, subject, username, name string
}

// Exchange verifies the ID token before exposing claims for account binding.
func (c PlatformOIDCConfig) Exchange(ctx context.Context, ep OIDCEndpoints, code, verifier, redirect, nonce string) (oidcIdentity, error) {
	secret := os.Getenv(oidcSecretEnv)
	if code == "" || nonce == "" {
		return oidcIdentity{}, errors.New("OIDC 授权码或登录流程信息不完整，请重新发起登录")
	}
	if secret == "" {
		return oidcIdentity{}, errors.New("管理 API 缺少 OIDC 客户端密钥")
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect}}
	basic := ep.authMethod == "client_secret_basic"
	if !basic {
		form.Set("client_id", c.ClientID)
		form.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return oidcIdentity{}, errors.New("OIDC 令牌地址无效")
	}
	if basic {
		req.SetBasicAuth(url.QueryEscape(c.ClientID), url.QueryEscape(secret))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var response struct {
		IDToken     string `json:"id_token"`
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := oidcJSON(req, &response); err != nil {
		return oidcIdentity{}, fmt.Errorf("OIDC 授权码换取令牌失败：%w", err)
	}
	if response.Error != "" {
		return oidcIdentity{}, fmt.Errorf("OIDC 授权码换取令牌失败：%w", oidcResponseError(http.StatusOK, response.Error))
	}
	if response.IDToken == "" {
		return oidcIdentity{}, errors.New("OIDC 令牌接口响应中缺少 id_token")
	}
	var pinned *oneIDKey
	if c.PublicJWK != "" {
		pinned, err = c.pinnedKey()
		if err != nil {
			return oidcIdentity{}, err
		}
	}
	claims, err := verifyIDToken(ctx, AuthProvider{Issuer: c.Issuer, Audience: c.ClientID, JWKSURL: ep.JWKSURL}, response.IDToken, pinned)
	if err != nil {
		if err == ErrDenied {
			return oidcIdentity{}, errors.New("OIDC ID Token 格式或验签密钥无效")
		}
		return oidcIdentity{}, fmt.Errorf("OIDC ID Token 校验失败：%w", err)
	}
	if _, exists := claims["nonce"]; !exists {
		return oidcIdentity{}, errors.New("OIDC ID Token 缺少请求的 nonce")
	}
	if claims["nonce"] != nonce {
		return oidcIdentity{}, errors.New("OIDC ID Token 的 nonce 与本次登录不匹配")
	}
	if claims["iat"] == nil {
		return oidcIdentity{}, errors.New("OIDC ID Token 缺少签发时间 iat")
	}
	if azp, ok := claims["azp"]; ok && azp != c.ClientID {
		return oidcIdentity{}, errors.New("OIDC ID Token 的 azp 与 Client ID 不匹配")
	}
	sub, ok := claims["sub"].(string)
	if !ok || sub == "" {
		return oidcIdentity{}, errors.New("OIDC ID Token 的 sub 必须为非空字符串")
	}
	username := sub
	if c.UsernameClaim != "" {
		username = claimString(claims[c.UsernameClaim])
	}
	name, _ := claims["name"].(string)
	return oidcIdentity{IDToken: response.IDToken, AccessToken: response.AccessToken, issuer: c.Issuer, subject: sub, username: username, name: strings.TrimSpace(name)}, nil
}

// ResolveOIDCUser finds or creates an OIDC account in the shared username directory. The immediate transaction
// serializes first logins with account creation, disablement and policy changes.
func (s *Store) ResolveOIDCUser(ctx context.Context, cfg PlatformOIDCConfig, identity oidcIdentity) (User, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	var revision int
	if err := tx.QueryRowContext(ctx, "SELECT REVISION_ FROM PLATFORM_OIDC_SETTING WHERE ID_=1").Scan(&revision); err != nil {
		return User{}, err
	}
	if !cfg.Enabled || revision != cfg.Revision || identity.issuer != cfg.Issuer || identity.subject == "" {
		return User{}, ErrDenied
	}
	u, err := scanUser(tx.QueryRowContext(ctx, selectUser+" WHERE i.ISSUER_=? AND i.SUBJECT_=?", identity.issuer, identity.subject))
	if err == nil {
		if !u.Active {
			return User{}, ErrDenied
		}
		return u, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return User{}, err
	}

	if identity.username == "" || len(identity.username) > 80 || strings.TrimSpace(identity.username) != identity.username {
		return User{}, ErrOIDCUsername
	}
	if !cfg.AutoCreateUsers {
		return User{}, ErrDenied
	}
	name := identity.name
	if name == "" {
		name = identity.username
	}
	if err := insertDirectoryUser(ctx, tx, identity.username, name, "!", &u.ID); err != nil {
		return User{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO OIDC_ACCOUNT(USER_ID_,ISSUER_,SUBJECT_) VALUES(?,?,?)", u.ID, identity.issuer, identity.subject); err != nil {
		return User{}, err
	}
	u, err = scanUser(tx.QueryRowContext(ctx, selectUser+" WHERE ID_=?", u.ID))
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	s.auditChange(ctx, s.Audit, "", "user.oidc.create", map[string]any{"user_id": u.ID})
	return u, nil
}

// PlatformBearerUser authenticates an upstream user without creating a web session.
func (s *Store) PlatformBearerUser(ctx context.Context, raw string) (User, error) {
	audience := strings.TrimSpace(os.Getenv("DATASCOPE_AUTH_BEARER_AUDIENCE"))
	if audience == "" || raw == "" {
		return User{}, ErrDenied
	}
	cfg, err := s.PlatformOIDC(ctx)
	if err != nil || !cfg.Enabled {
		return User{}, ErrDenied
	}
	provider := AuthProvider{Issuer: cfg.Issuer, Audience: audience}
	var pinned *oneIDKey
	if cfg.PublicJWK != "" {
		pinned, err = cfg.pinnedKey()
		if err != nil {
			return User{}, err
		}
	} else {
		provider.JWKSURL = os.Getenv("DATASCOPE_AUTH_BEARER_JWKS_URL")
		if !authURL(provider.JWKSURL) {
			return User{}, ErrDenied
		}
	}
	claims, err := verifyIDToken(ctx, provider, raw, pinned)
	if err != nil {
		return User{}, err
	}
	sub, ok := claims["sub"].(string)
	if !ok || strings.TrimSpace(sub) == "" {
		return User{}, ErrDenied
	}
	username := sub
	if cfg.UsernameClaim != "" {
		username = claimString(claims[cfg.UsernameClaim])
	}
	name, _ := claims["name"].(string)
	return s.ResolveOIDCUser(ctx, cfg, oidcIdentity{issuer: cfg.Issuer, subject: sub, username: username, name: strings.TrimSpace(name)})
}
