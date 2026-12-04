// The gateway receives an opaque bearer scoped to one space, member and
// policy. Only DataScope opens it and presents the access token to UserInfo.
package management

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

type chatOAuthSession struct {
	AccessToken string
	Expires     int64
}

func (s *Store) chatCipher(create bool) (cipher.AEAD, error) {
	path := s.Path + ".chat-oauth.key"
	key, err := os.ReadFile(path)
	if os.IsNotExist(err) && create {
		if err = publishCredentialKey(path); err != nil {
			return nil, err
		}
		key, err = os.ReadFile(path)
	}
	if err != nil || len(key) != 32 {
		return nil, errors.New("无法读取小君 AI 会话密钥")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func chatOAuthScope(org string, cfg SpaceAuthentication, u User, platform PlatformOIDCConfig) ([]byte, error) {
	return json.Marshal([]any{org, cfg, u.ID, u.AuthVersion, platform.Revision})
}

// Pin the destination before releasing a platform access token. Space owners
// can edit their own UserInfo URL but cannot choose where login tokens go.
func (s *Store) ChatOAuthCredential(ctx context.Context, org string, cfg SpaceAuthentication, u User, session SessionCredentials) (string, error) {
	platform, err := s.PlatformOIDC(ctx)
	if err != nil {
		return "", err
	}
	if cfg.Mode != "OAUTH" || !platform.Enabled || platform.Issuer != cfg.Issuer || !u.Active || !s.Member(ctx, org, u.ID) {
		return "", ErrDenied
	}
	if session.AccessToken == "" || session.IDToken == "" || session.ExpiresAt <= time.Now().Unix() {
		return "", errors.New("请重新登录 DataScope 后再次打开小君 AI")
	}
	var metadata struct {
		Issuer   string `json:"issuer"`
		UserInfo string `json:"userinfo_endpoint"`
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(platform.Issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil || oidcJSON(req, &metadata) != nil || metadata.Issuer != platform.Issuer || !authURL(metadata.UserInfo) || metadata.UserInfo != cfg.UserInfoURL {
		return "", errors.New("空间 UserInfo 地址与企业登录签发方的发现信息不一致")
	}
	if _, err = s.spaceIdentityGrants(ctx, org, cfg, session.AccessToken, u.ID); err != nil {
		return "", err
	}
	scope, err := chatOAuthScope(org, cfg, u, platform)
	if err != nil {
		return "", err
	}
	cipher, err := s.chatCipher(true)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(chatOAuthSession{session.AccessToken, session.ExpiresAt})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(cipher.Seal(nil, nil, payload, scope)), nil
}

func (s *Store) ChatOAuthGrants(ctx context.Context, org string, cfg SpaceAuthentication, member int64, credential string) ([]BusinessAccount, error) {
	u, err := s.User(ctx, member)
	if err != nil || !u.Active || !s.Member(ctx, org, member) {
		return nil, ErrDenied
	}
	platform, err := s.PlatformOIDC(ctx)
	if err != nil {
		return nil, err
	}
	if cfg.Mode != "OAUTH" || !platform.Enabled || platform.Issuer != cfg.Issuer {
		return nil, ErrDenied
	}
	scope, err := chatOAuthScope(org, cfg, u, platform)
	if err != nil {
		return nil, err
	}
	b, err := base64.RawURLEncoding.DecodeString(credential)
	if err != nil {
		return nil, ErrDenied
	}
	cipher, err := s.chatCipher(false)
	if err != nil {
		return nil, err
	}
	payload, err := cipher.Open(nil, nil, b, scope)
	if err != nil {
		return nil, ErrDenied
	}
	var session chatOAuthSession
	if json.Unmarshal(payload, &session) != nil || session.Expires <= time.Now().Unix() {
		return nil, ErrDenied
	}
	return s.spaceIdentityGrants(ctx, org, cfg, session.AccessToken, u.ID)
}
