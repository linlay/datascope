package management

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"datascope-server/internal/requesttiming"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type AuthProvider struct {
	ID              string `json:"id" yaml:"id"`
	Name            string `json:"name" yaml:"name"`
	Type            string `json:"type" yaml:"type"`
	Enabled         bool   `json:"enabled" yaml:"enabled"`
	Issuer          string `json:"issuer,omitempty" yaml:"issuer,omitempty"`
	AuthorizeURL    string `json:"authorize_url,omitempty" yaml:"authorizeUrl,omitempty"`
	TokenURL        string `json:"token_url,omitempty" yaml:"tokenUrl,omitempty"`
	UserInfoURL     string `json:"userinfo_url,omitempty" yaml:"userinfoUrl,omitempty"`
	AccountURL      string `json:"account_url,omitempty" yaml:"accountUrl,omitempty"`
	ClientID        string `json:"client_id,omitempty" yaml:"clientId,omitempty"`
	SecretEnv       string `json:"secret_env,omitempty" yaml:"secretEnv,omitempty"`
	SubjectClaim    string `json:"subject_claim,omitempty" yaml:"subjectClaim,omitempty"`
	UsernameClaim   string `json:"username_claim,omitempty" yaml:"usernameClaim,omitempty"`
	BusinessIDClaim string `json:"business_id_claim,omitempty" yaml:"businessIdClaim,omitempty"`
	JWKSURL         string `json:"jwks_url,omitempty" yaml:"jwksUrl,omitempty"`
	PublicKeyPEM    string `json:"public_key_pem,omitempty" yaml:"publicKeyPem,omitempty"`
	Audience        string `json:"audience,omitempty" yaml:"audience,omitempty"`
	HeaderName      string `json:"header_name,omitempty" yaml:"headerName,omitempty"`
}
type AuthPolicy struct {
	ID             string   `json:"id" yaml:"id"`
	Name           string   `json:"name" yaml:"name"`
	Mode           string   `json:"mode" yaml:"mode"`
	ProviderID     string   `json:"provider_id,omitempty" yaml:"providerId,omitempty"`
	Permissions    []string `json:"permissions,omitempty" yaml:"permissions,omitempty"`
	BusinessUserID int64    `json:"business_user_id,omitempty" yaml:"businessUserId,omitempty"`
}
type AuthBinding struct {
	TargetType string `json:"target_type" yaml:"targetType"`
	TargetID   string `json:"target_id" yaml:"targetId"`
	PolicyID   string `json:"policy_id" yaml:"policyId"`
}
type AuthConfig struct {
	Revision        int            `json:"revision" yaml:"revision"`
	DefaultPolicyID string         `json:"default_policy_id" yaml:"defaultPolicyId"`
	Providers       []AuthProvider `json:"providers" yaml:"providers"`
	Policies        []AuthPolicy   `json:"policies" yaml:"policies"`
	Bindings        []AuthBinding  `json:"bindings" yaml:"bindings"`
}

// DatabaseAuthConnection is stored in the owning source's SOURCE_CONFIG.
// Empty Source preserves the legacy shared-provider behavior.
type DatabaseAuthConnection struct {
	Source   string        `json:"source,omitempty" yaml:"source,omitempty"`
	Access   *AuthPolicy   `json:"access,omitempty" yaml:"access,omitempty"`
	Provider *AuthProvider `json:"provider,omitempty" yaml:"provider,omitempty"`
}
type ResolvedAuth struct {
	store *Store

	Source   string       `json:"source,omitempty" yaml:"source,omitempty"`
	Policy   AuthPolicy   `json:"policy" yaml:"policy"`
	Provider AuthProvider `json:"provider" yaml:"provider"`
	Revision int          `json:"revision" yaml:"revision"`
}

func (s *Store) initAuth() error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec(`CREATE TABLE IF NOT EXISTS AUTH_PROVIDER(ID_ TEXT PRIMARY KEY,NAME_ TEXT NOT NULL,TYPE_ TEXT NOT NULL,CONFIG_JSON_ TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS AUTH_POLICY(ID_ TEXT PRIMARY KEY,NAME_ TEXT NOT NULL,MODE_ TEXT NOT NULL,PROVIDER_ID_ TEXT NOT NULL,CONFIG_JSON_ TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS AUTH_BINDING(TARGET_TYPE_ TEXT NOT NULL,TARGET_ID_ TEXT NOT NULL,POLICY_ID_ TEXT NOT NULL,PRIMARY KEY(TARGET_TYPE_,TARGET_ID_));
 CREATE TABLE IF NOT EXISTS AUTH_SETTING(ID_ INTEGER PRIMARY KEY CHECK(ID_=1),REVISION_ INTEGER NOT NULL,DEFAULT_POLICY_ID_ TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS CUTEJ_SETTING(ID_ INTEGER PRIMARY KEY CHECK(ID_=1), CONFIG_JSON_ TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS PLATFORM_OIDC_SETTING(ID_ INTEGER PRIMARY KEY CHECK(ID_=1),REVISION_ INTEGER NOT NULL,CONFIG_JSON_ TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS PLATFORM_OIDC_IDENTITY(
   ISSUER_ TEXT NOT NULL, SUBJECT_ TEXT NOT NULL,
   USER_ID_ INTEGER NOT NULL UNIQUE REFERENCES PLATFORM_USER(ID_) ON DELETE CASCADE,
   AUTO_CREATED_ INTEGER NOT NULL CHECK(AUTO_CREATED_ IN (0,1)),
   PRIMARY KEY(ISSUER_,SUBJECT_));
 CREATE TABLE IF NOT EXISTS ENTERPRISE_ACCOUNT(USER_ID_ INTEGER PRIMARY KEY REFERENCES PLATFORM_USER(ID_) ON DELETE CASCADE, REALM_ TEXT NOT NULL,SUBJECT_ TEXT NOT NULL,UNIQUE(REALM_,SUBJECT_));
 CREATE TABLE IF NOT EXISTS OIDC_ACCOUNT(USER_ID_ INTEGER PRIMARY KEY REFERENCES PLATFORM_USER(ID_) ON DELETE CASCADE, ISSUER_ TEXT NOT NULL, SUBJECT_ TEXT NOT NULL, UNIQUE(ISSUER_,SUBJECT_));
 INSERT INTO OIDC_ACCOUNT(USER_ID_,ISSUER_,SUBJECT_) SELECT USER_ID_,ISSUER_,SUBJECT_ FROM PLATFORM_OIDC_IDENTITY WHERE AUTO_CREATED_=1 AND NOT EXISTS(SELECT 1 FROM SCHEMA_VERSION WHERE VERSION_=5);
 INSERT OR IGNORE INTO SCHEMA_VERSION VALUES(5,CURRENT_TIMESTAMP);
 INSERT OR IGNORE INTO PLATFORM_OIDC_SETTING VALUES(1,0,'{}');`)
	if e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	var count int
	if e = s.DB.QueryRow("SELECT COUNT(*) FROM AUTH_SETTING").Scan(&count); e != nil {
		return e
	}
	if count != 0 {
		return nil
	}
	cfg := AuthConfig{DefaultPolicyID: "space", Providers: []AuthProvider{{ID: "platform-account", Name: "平台账号", Type: "PLATFORM_ACCOUNT", Enabled: true}}, Policies: []AuthPolicy{{ID: "space", Name: "空间鉴权", Mode: "SPACE"}, {ID: "platform-account", Name: "平台账号登录", Mode: "ACCOUNT", ProviderID: "platform-account"}, {ID: "anonymous", Name: "匿名只读入口", Mode: "NONE", Permissions: []string{"query"}}}, Bindings: []AuthBinding{{TargetType: "API", TargetID: "platform", PolicyID: "platform-account"}}}
	ids, _ := s.sourceIDs()
	for _, id := range ids {
		cfg.Bindings = append(cfg.Bindings, AuthBinding{TargetType: "DATABASE", TargetID: id, PolicyID: "space"})
	}
	return s.SaveAuthConfig(context.Background(), cfg)
}
func (s *Store) AuthConfig(ctx context.Context) (AuthConfig, error) {
	return s.authConfig(ctx, true)
}

func (s *Store) GlobalAuthProviders(ctx context.Context) ([]AuthProvider, error) {
	cfg, err := s.authConfig(ctx, false)
	return cfg.Providers, err
}

func (s *Store) authConfig(ctx context.Context, includeDatabaseBindings bool) (AuthConfig, error) {
	if err := s.recoverPending(ctx); err != nil {
		return AuthConfig{}, err
	}
	cfg := AuthConfig{Providers: []AuthProvider{}, Policies: []AuthPolicy{}, Bindings: []AuthBinding{}}
	if e := s.DB.QueryRowContext(ctx, "SELECT REVISION_,DEFAULT_POLICY_ID_ FROM AUTH_SETTING WHERE ID_=1").Scan(&cfg.Revision, &cfg.DefaultPolicyID); e != nil {
		return cfg, e
	}
	for _, table := range []string{"AUTH_PROVIDER", "AUTH_POLICY"} {
		rows, e := s.DB.QueryContext(ctx, "SELECT CONFIG_JSON_ FROM "+table+" ORDER BY ID_")
		if e != nil {
			return cfg, e
		}
		for rows.Next() {
			var raw string
			if e = rows.Scan(&raw); e != nil {
				rows.Close()
				return cfg, e
			}
			if table == "AUTH_PROVIDER" {
				var p AuthProvider
				if e = json.Unmarshal([]byte(raw), &p); e != nil {
					return cfg, e
				}
				cfg.Providers = append(cfg.Providers, p)
			} else {
				var p AuthPolicy
				if e = json.Unmarshal([]byte(raw), &p); e != nil {
					return cfg, e
				}
				cfg.Policies = append(cfg.Policies, p)
			}
		}
		rows.Close()
	}
	rows, e := s.DB.QueryContext(ctx, "SELECT TARGET_TYPE_,TARGET_ID_,POLICY_ID_ FROM AUTH_BINDING ORDER BY TARGET_TYPE_,TARGET_ID_")
	if e != nil {
		return cfg, e
	}
	defer rows.Close()
	for rows.Next() {
		var b AuthBinding
		if e = rows.Scan(&b.TargetType, &b.TargetID, &b.PolicyID); e != nil {
			return cfg, e
		}
		cfg.Bindings = append(cfg.Bindings, b)
	}
	if err := rows.Err(); err != nil {
		return cfg, err
	}
	rows.Close()
	retired := map[string]bool{"demo-oauth": true, "business-account": true}
	for _, p := range cfg.Providers {
		if p.Type == "DEMO_OAUTH" || p.Type == "BUSINESS_ACCOUNT" {
			retired[p.ID] = true
		}
	}
	cfg.Providers = slices.DeleteFunc(cfg.Providers, func(p AuthProvider) bool { return retired[p.ID] })
	for i, p := range cfg.Policies {
		if retired[p.ProviderID] {
			cfg.Policies[i] = AuthPolicy{ID: p.ID, Name: "空间鉴权", Mode: "SPACE"}
		}
	}
	if !includeDatabaseBindings {
		return cfg, nil
	}
	ids, err := s.sourceIDs()
	if err != nil {
		return cfg, err
	}
	for _, id := range ids {
		x, err := s.Source(ctx, id)
		if err != nil {
			return cfg, err
		}
		if err = x.withState(ctx, false, func(st *sourceState) error {
			if st.BindingPolicyID != "" {
				cfg.Bindings = append(cfg.Bindings, AuthBinding{TargetType: "DATABASE", TargetID: id, PolicyID: st.BindingPolicyID})
			}
			return nil
		}); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}
func authURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Host != "" && u.User == nil && u.Fragment == "" && (u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))
}
func validateAuthProvider(p AuthProvider) error {
	if !sourceID.MatchString(p.ID) || p.Name == "" || !slices.Contains([]string{"PLATFORM_ACCOUNT", "BUSINESS_ACCOUNT", "DEMO_OAUTH", "ENTERPRISE_OAUTH", "ENTERPRISE_ACCOUNT_API", "ONEID", "STATIC_TOKEN"}, p.Type) {
		return fmt.Errorf("认证提供方无效: %s", p.ID)
	}
	if p.Type == "ENTERPRISE_OAUTH" {
		for _, u := range []string{p.Issuer, p.AuthorizeURL, p.TokenURL, p.UserInfoURL} {
			if !authURL(u) {
				return fmt.Errorf("企业 OAuth 需要 HTTPS 或本机测试的 issuer/授权/令牌/用户信息地址")
			}
		}
		if p.ClientID == "" {
			return fmt.Errorf("企业 OAuth 需要 client_id")
		}
	}
	if p.Type == "ENTERPRISE_ACCOUNT_API" && !authURL(p.AccountURL) {
		return fmt.Errorf("企业账号认证接口地址无效")
	}
	if p.SecretEnv != "" && !regexpEnv.MatchString(p.SecretEnv) {
		return fmt.Errorf("认证密钥需使用 DATASCOPE_AUTH_ 开头的环境变量")
	}
	if p.Type == "ONEID" {
		if !authURL(p.Issuer) || strings.TrimSpace(p.Audience) == "" {
			return fmt.Errorf("OneID 需要有效的 issuer 和 audience")
		}
		hasJWKS, hasPEM := strings.TrimSpace(p.JWKSURL) != "", strings.TrimSpace(p.PublicKeyPEM) != ""
		if hasJWKS == hasPEM {
			return fmt.Errorf("OneID 的 JWKS 地址与 PEM 公钥必须且只能配置一种")
		}
		if hasJWKS && !authURL(p.JWKSURL) {
			return fmt.Errorf("OneID JWKS 地址需要 HTTPS 或本机测试地址")
		}
		if hasPEM {
			if _, err := parseOneIDPublicKey(p.PublicKeyPEM); err != nil {
				return err
			}
		}
	}
	if p.Type == "STATIC_TOKEN" && (p.SecretEnv != "" && !regexpEnv.MatchString(p.SecretEnv) || !validTokenHeader(p.HeaderName)) {
		return fmt.Errorf("Token 需要有效的自定义请求头（留空使用 Bearer）；旧环境变量引用须以 DATASCOPE_AUTH_ 开头")
	}
	return nil
}

func authProviderMatches(mode, provider string) bool {
	switch mode {
	case "ACCOUNT":
		return slices.Contains([]string{"PLATFORM_ACCOUNT", "BUSINESS_ACCOUNT", "ENTERPRISE_ACCOUNT_API"}, provider)
	case "OAUTH":
		return provider == "DEMO_OAUTH" || provider == "ENTERPRISE_OAUTH"
	case "ONEID":
		return provider == "ONEID"
	case "TOKEN":
		return provider == "STATIC_TOKEN"
	}
	return false
}
func validateAuth(cfg AuthConfig) error {
	providers := map[string]AuthProvider{}
	for _, p := range cfg.Providers {
		if retiredDatabaseProvider(&p) {
			return fmt.Errorf("认证提供方已停用: %s", p.ID)
		}
		if err := validateAuthProvider(p); err != nil {
			return err
		}
		if _, ok := providers[p.ID]; ok {
			return fmt.Errorf("认证提供方重复")
		}
		providers[p.ID] = p
	}
	policies := map[string]AuthPolicy{}
	for _, p := range cfg.Policies {
		if !sourceID.MatchString(p.ID) || p.Name == "" || !slices.Contains([]string{"SPACE", "ACCOUNT", "OAUTH", "NONE", "ONEID", "TOKEN"}, p.Mode) {
			return fmt.Errorf("认证策略无效")
		}
		if _, ok := policies[p.ID]; ok {
			return fmt.Errorf("认证策略重复")
		}
		provider, ok := providers[p.ProviderID]
		if p.Mode != "NONE" && p.Mode != "SPACE" {
			if !ok || !provider.Enabled {
				return fmt.Errorf("策略引用不可用的认证提供方")
			}
			if !authProviderMatches(p.Mode, provider.Type) {
				return fmt.Errorf("认证方式与提供方类型不匹配")
			}
		}
		if p.Mode == "TOKEN" && p.BusinessUserID <= 0 {
			return fmt.Errorf("Token 策略需要正整数业务身份")
		}
		for _, cap := range p.Permissions {
			if !slices.Contains(BusinessPermissions, cap) {
				return fmt.Errorf("未知业务能力 %s", cap)
			}
		}
		policies[p.ID] = p
	}
	if p, ok := policies[cfg.DefaultPolicyID]; ok && providers[p.ProviderID].Type == "PLATFORM_ACCOUNT" {
		return fmt.Errorf("业务默认认证不能使用平台账号")
	}
	if _, ok := policies[cfg.DefaultPolicyID]; !ok {
		return fmt.Errorf("需要有效的全局默认认证策略")
	}
	seen := map[string]bool{}
	for _, b := range cfg.Bindings {
		if !slices.Contains([]string{"API", "DATABASE"}, b.TargetType) || b.TargetID == "" {
			return fmt.Errorf("认证绑定目标无效")
		}
		p, ok := policies[b.PolicyID]
		if !ok || seen[b.TargetType+"/"+b.TargetID] {
			return fmt.Errorf("认证绑定重复或策略不存在")
		}
		if b.TargetType == "API" && (p.Mode == "SPACE" || p.Mode == "NONE" || p.Mode == "ONEID" || p.Mode == "TOKEN" || providers[p.ProviderID].Type == "BUSINESS_ACCOUNT" || providers[p.ProviderID].Type == "DEMO_OAUTH") {
			return fmt.Errorf("平台管理入口需要平台账号或企业认证")
		}
		if b.TargetType == "DATABASE" && providers[p.ProviderID].Type == "PLATFORM_ACCOUNT" {
			return fmt.Errorf("业务数据库不能使用平台管理账号认证")
		}
		seen[b.TargetType+"/"+b.TargetID] = true
	}
	if !seen["API/platform"] {
		return fmt.Errorf("必须保留平台管理入口的认证绑定")
	}
	return nil
}

var regexpEnv = regexp.MustCompile(`^DATASCOPE_AUTH_[A-Z0-9_]+$`)

func (s *Store) SaveAuthConfig(ctx context.Context, cfg AuthConfig) error {
	invalidateRequestSnapshot(ctx)
	if e := validateAuth(cfg); e != nil {
		return e
	}
	return fileLock(ctx, s.Path+".config.lock", func() error {
		if err := s.recoverPendingLocked(ctx); err != nil {
			return err
		}
		var revision int
		e := s.DB.QueryRowContext(ctx, "SELECT REVISION_ FROM AUTH_SETTING WHERE ID_=1").Scan(&revision)
		if e != nil && e != sql.ErrNoRows {
			return e
		}
		if revision != cfg.Revision {
			return fmt.Errorf("认证配置已变更，请刷新后重试")
		}
		bindings := map[string]string{}
		for _, b := range cfg.Bindings {
			if b.TargetType == "DATABASE" {
				bindings[b.TargetID] = b.PolicyID
			}
		}
		change := configurationChange{Sources: map[string]*sourceState{}, Authentication: &cfg}
		ids, e := s.sourceIDs()
		if e != nil {
			return e
		}
		for _, id := range ids {
			x, e := s.Source(ctx, id)
			if e != nil {
				return e
			}
			if e = x.withState(ctx, false, func(st *sourceState) error {
				key := bindings[id]
				delete(bindings, id)
				if st.BindingPolicyID != key {
					st.BindingPolicyID = key
					change.Sources[id] = st
				}
				return nil
			}); e != nil {
				return e
			}
		}
		if len(bindings) > 0 {
			return fmt.Errorf("认证绑定引用不存在的数据源")
		}
		if e = s.commitChange(ctx, change); e != nil {
			return e
		}
		s.auditChange(ctx, s.Audit, "", "authentication.save", map[string]any{"revision": cfg.Revision + 1})
		return nil
	})
}
func (s *Store) ResolveAuth(ctx context.Context, kind, id string) (ResolvedAuth, error) {
	if snapshot := snapshotFrom(ctx); snapshot != nil {
		return snapshot.resolveAuth(ctx, s, kind, id)
	}
	return s.resolveAuth(ctx, kind, id)
}

func (s *Store) resolveAuth(ctx context.Context, kind, id string) (ResolvedAuth, error) {
	defer requesttiming.Start(ctx, "resolve_auth")()
	// Resolve only this target. AuthConfig also enumerates every database's
	// YAML bindings for the settings editor, which is unnecessary on requests.
	cfg, e := s.authConfig(ctx, false)
	if e != nil {
		return ResolvedAuth{}, e
	}
	key := cfg.DefaultPolicyID
	if kind == "API" {
		for _, b := range cfg.Bindings {
			if b.TargetType == "API" && b.TargetID == "platform" {
				key = b.PolicyID
				break
			}
		}
	}
	for _, b := range cfg.Bindings {
		if b.TargetType == kind && b.TargetID == id {
			key = b.PolicyID
			break
		}
	}
	var database map[string]any
	if kind == "DATABASE" {
		x, err := s.Source(ctx, id)
		if err != nil && err != sql.ErrNoRows {
			return ResolvedAuth{}, err
		}
		if err == nil {
			err = x.withState(ctx, false, func(st *sourceState) error {
				if st.Database == nil {
					return sql.ErrNoRows
				}
				database = st.Database
				if st.BindingPolicyID != "" {
					key = st.BindingPolicyID
				}
				return nil
			})
			if err != nil {
				return ResolvedAuth{}, err
			}
		}
	}
	out := ResolvedAuth{Revision: cfg.Revision, store: s}
	for _, p := range cfg.Policies {
		if p.ID == key {
			out.Policy = p
			break
		}
	}
	if database != nil {
		raw, _ := json.Marshal(database)
		var source struct {
			Authentication *DatabaseAuthConnection `json:"authentication" yaml:"authentication"`
		}
		if err := json.Unmarshal(raw, &source); err != nil {
			return out, err
		}
		if source.Authentication != nil {
			connection := *source.Authentication
			if connection.Access != nil && (retiredDatabaseProvider(connection.Provider) || connection.Source != "DATABASE" && (connection.Access.ProviderID == "demo-oauth" || connection.Access.ProviderID == "business-account")) {
				out.Policy = AuthPolicy{ID: "space", Name: "空间鉴权", Mode: "SPACE"}
				return out, nil
			}
			if err := validateDatabaseAuth(connection, cfg.Providers); err != nil {
				return out, err
			}
			if connection.Access != nil {
				out.Policy = *connection.Access
			}
			if connection.Source == "DATABASE" {
				out.Provider = *connection.Provider
				out.Source = "DATABASE"
				return out, nil
			}
		}
	}
	for _, p := range cfg.Providers {
		if out.Policy.Mode != "NONE" && p.ID == out.Policy.ProviderID {
			out.Provider = p
			break
		}
	}
	if kind == "DATABASE" && out.Policy.ID == "" && (key == "business-account" || key == "demo-oauth") {
		out.Policy = AuthPolicy{ID: "space", Name: "空间鉴权", Mode: "SPACE"}
	}
	if out.Policy.ID == "" {
		return out, ErrDenied
	}
	return out, nil
}

// Database policies may reuse global providers or own a complete connection.
// Editing a database never rewrites global auth or expires platform sessions.
func (s *Store) ValidateDatabaseAuth(ctx context.Context, connection DatabaseAuthConnection) error {
	if connection.Source == "DATABASE" {
		return validateDatabaseAuth(connection, nil)
	}
	cfg, err := s.AuthConfig(ctx)
	if err != nil {
		return err
	}
	return validateDatabaseAuth(connection, cfg.Providers)
}
func retiredDatabaseProvider(p *AuthProvider) bool {
	return p != nil && (p.Type == "BUSINESS_ACCOUNT" || p.Type == "DEMO_OAUTH")
}
func validateDatabaseAuth(connection DatabaseAuthConnection, providers []AuthProvider) error {
	if retiredDatabaseProvider(connection.Provider) {
		return errors.New("请选择空间鉴权或企业身份提供方")
	}
	if connection.Source != "" && connection.Source != "GLOBAL" && connection.Source != "DATABASE" {
		return fmt.Errorf("认证配置来源无效")
	}
	if connection.Source == "DATABASE" {
		if connection.Provider == nil || connection.Access == nil || connection.Access.Mode == "NONE" {
			return fmt.Errorf("本库独立认证需要提供方及认证策略")
		}
		if err := validateAuthProvider(*connection.Provider); err != nil {
			return err
		}
		providers = []AuthProvider{*connection.Provider}
	} else if connection.Provider != nil {
		return fmt.Errorf("使用全局提供方时不能保存本库独立连接")
	}
	if connection.Access == nil {
		return nil
	}
	return validateBusinessAuth(*connection.Access, providers)
}
func validateBusinessAuth(p AuthPolicy, providers []AuthProvider) error {
	if !slices.Contains([]string{"SPACE", "NONE", "ACCOUNT", "OAUTH", "ONEID", "TOKEN"}, p.Mode) {
		return fmt.Errorf("认证方式无效")
	}
	if p.ID == "" || p.Name == "" || p.BusinessUserID < 0 {
		return fmt.Errorf("业务认证策略无效")
	}
	if (p.Mode == "NONE" || p.Mode == "SPACE") && p.ProviderID != "" {
		return fmt.Errorf("无需认证时不能指定提供方")
	}
	if p.Mode == "TOKEN" && p.BusinessUserID <= 0 {
		return fmt.Errorf("Token 策略需要正整数业务身份")
	}
	if p.Mode != "NONE" && p.Mode != "SPACE" {
		valid := false
		for _, provider := range providers {
			if provider.ID != p.ProviderID || !provider.Enabled {
				continue
			}
			valid = provider.Type != "PLATFORM_ACCOUNT" && authProviderMatches(p.Mode, provider.Type)
		}
		if !valid {
			return fmt.Errorf("请选择与认证方式匹配且已启用的业务认证提供方")
		}
	}
	for _, permission := range p.Permissions {
		if !slices.Contains(BusinessPermissions, permission) {
			return fmt.Errorf("未知业务能力 %s", permission)
		}
	}
	return nil
}
func (r ResolvedAuth) Fingerprint() string {
	b, _ := json.Marshal(r)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (r ResolvedAuth) Local() bool {
	return r.Policy.Mode == "SPACE" || r.Provider.Type == "BUSINESS_ACCOUNT" || r.Provider.Type == "DEMO_OAUTH"
}
func externalID(provider, subject string) int64 {
	sum := sha256.Sum256([]byte(provider + "/" + subject))
	return int64(binary.BigEndian.Uint64(sum[:8])&((1<<52)-1)) + 1
}

func (r ResolvedAuth) Identity(database string, claims map[string]any) (BusinessAccount, error) {
	subjectKey := r.Provider.SubjectClaim
	if subjectKey == "" {
		subjectKey = "sub"
	}
	subject := claimString(claims[subjectKey])
	if subject == "" {
		return BusinessAccount{}, ErrDenied
	}
	key := r.Provider.BusinessIDClaim
	if key == "" {
		key = "employee_id"
	}
	value := claimString(claims[key])
	if database == "" && value == "" {
		value = "1"
	}
	business, e := strconv.ParseInt(value, 10, 64)
	if e != nil || business <= 0 {
		return BusinessAccount{}, fmt.Errorf("企业身份缺少有效业务员工编号")
	}
	name := claimString(claims["name"])
	providerKey := r.Provider.ID
	if r.Source == "DATABASE" {
		providerKey = "database:" + database + ":" + providerKey
	}
	externalSubject := subject
	if r.Provider.Type == "ENTERPRISE_OAUTH" {
		externalSubject, _ = claims["sub"].(string)
	}
	a := BusinessAccount{ExternalSubject: externalSubject, ID: externalID(providerKey, subject), DatabaseID: database, Username: subject, Name: name, BusinessUserID: business, Permissions: r.Policy.Permissions, Active: true, AuthVersion: int64(r.Revision)}
	if r.Provider.UsernameClaim != "" {
		name := claimString(claims[r.Provider.UsernameClaim])
		if name == "" {
			return BusinessAccount{}, ErrDenied
		}
		a.Username = name
	}
	return a, nil
}
func claimString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return string(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}
func providerRequest(ctx context.Context, p AuthProvider, endpoint, method, token string, body io.Reader) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return nil, e
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	} else if p.SecretEnv != "" {
		secret := os.Getenv(p.SecretEnv)
		if secret == "" {
			return nil, fmt.Errorf("认证接口密钥未配置")
		}
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return nil, fmt.Errorf("企业认证服务暂不可用")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, ErrDenied
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, 1024*1024))
	dec.UseNumber()
	var claims map[string]any
	if e = dec.Decode(&claims); e != nil {
		return nil, ErrDenied
	}
	if active, exists := claims["active"]; exists && active != true {
		return nil, ErrDenied
	}
	return claims, nil
}
func (r ResolvedAuth) VerifyBearer(ctx context.Context, database, token string) (BusinessAccount, error) {
	defer requesttiming.Start(ctx, "verify_token")()
	if r.Policy.Mode == "ONEID" && r.Provider.Type == "ONEID" {
		claims, err := verifyIDToken(ctx, r.Provider, token, nil)
		if err != nil {
			if _, detailed := err.(idTokenProblem); detailed {
				return BusinessAccount{}, ErrDenied
			}
			return BusinessAccount{}, err
		}
		return r.Identity(database, claims)
	}
	if r.Policy.Mode == "TOKEN" && r.Provider.Type == "STATIC_TOKEN" {
		return r.verifyStaticToken(database, token)
	}
	if r.Policy.Mode != "OAUTH" || r.Provider.Type != "ENTERPRISE_OAUTH" || token == "" {
		return BusinessAccount{}, ErrDenied
	}
	claims, e := providerRequest(ctx, r.Provider, r.Provider.UserInfoURL, "GET", token, nil)
	if e != nil {
		return BusinessAccount{}, e
	}
	return r.Identity(database, claims)
}
func (s *Store) VerifyAccount(ctx context.Context, r ResolvedAuth, database, username, password string) (BusinessAccount, error) {
	if r.Policy.Mode != "ACCOUNT" {
		return BusinessAccount{}, ErrDenied
	}

	if r.Provider.Type != "ENTERPRISE_ACCOUNT_API" {
		return BusinessAccount{}, ErrDenied
	}
	raw, _ := json.Marshal(map[string]string{"username": username, "password": password})
	claims, e := providerRequest(ctx, r.Provider, r.Provider.AccountURL, "POST", "", strings.NewReader(string(raw)))
	if e != nil {
		return BusinessAccount{}, e
	}
	return r.Identity(database, claims)
}

// Changing the identity endpoint or claim mapping creates a distinct trust domain.
func (p AuthProvider) enterpriseRealm() string {
	endpoint := p.AccountURL
	if p.Type == "ENTERPRISE_OAUTH" {
		endpoint = p.Issuer
	} else if p.Type != "ENTERPRISE_ACCOUNT_API" {
		return ""
	}
	claim := p.SubjectClaim
	if claim == "" || p.Type == "ENTERPRISE_OAUTH" {
		claim = "sub"
	}
	key, _ := json.Marshal([]string{p.Type, p.ID, endpoint, claim})
	return string(key)
}

func (s *Store) CreateEnterpriseUser(ctx context.Context, provider, subject, name, display string) (User, error) {
	if subject == "" || name == "" || len(name) > 80 || strings.TrimSpace(name) != name {
		return User{}, fmt.Errorf("需要唯一用户名和企业身份标识")
	}
	providers, err := s.GlobalAuthProviders(ctx)
	if err != nil {
		return User{}, err
	}
	var id int64
	for _, p := range providers {
		realm := p.enterpriseRealm()
		if p.ID != provider || !p.Enabled || realm == "" {
			continue
		}
		err = s.Change(ctx, "user.enterprise.create", "", map[string]string{"username": name, "provider": provider}, func(tx *sql.Tx) error {
			if err := insertDirectoryUser(ctx, tx, name, display, "!", &id); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO ENTERPRISE_ACCOUNT VALUES(?,?,?)", id, realm, subject)
			return err
		})
		if err != nil {
			return User{}, err
		}
		return s.User(ctx, id)
	}
	return User{}, ErrDenied
}

func (s *Store) PlatformIdentity(ctx context.Context, p ResolvedAuth, a BusinessAccount) (User, error) {
	realm := p.Provider.enterpriseRealm()
	if realm == "" || a.ExternalSubject == "" {
		return User{}, ErrDenied
	}
	u, err := scanUser(s.DB.QueryRowContext(ctx, selectUser+" WHERE u.ID_=(SELECT USER_ID_ FROM ENTERPRISE_ACCOUNT WHERE REALM_=? AND SUBJECT_=?)", realm, a.ExternalSubject))
	if errors.Is(err, sql.ErrNoRows) || err == nil && !u.Active {
		return User{}, ErrDenied
	}
	return u, err
}

// ExchangeCode uses PKCE and a fixed server callback; claims come only from
// the configured provider's authenticated userinfo response.
func (r ResolvedAuth) ExchangeCode(ctx context.Context, database, code, verifier, redirect string) (BusinessAccount, string, error) {
	values := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect}, "client_id": {r.Provider.ClientID}}
	if r.Provider.SecretEnv != "" {
		secret := os.Getenv(r.Provider.SecretEnv)
		if secret == "" {
			return BusinessAccount{}, "", ErrDenied
		}
		values.Set("client_secret", secret)
	}
	req, e := http.NewRequestWithContext(ctx, "POST", r.Provider.TokenURL, strings.NewReader(values.Encode()))
	if e != nil {
		return BusinessAccount{}, "", e
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return BusinessAccount{}, "", ErrDenied
	}
	defer res.Body.Close()
	var token struct {
		Access string `json:"access_token" yaml:"accessToken"`
		Type   string `json:"token_type" yaml:"tokenType"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&token) != nil || !strings.EqualFold(token.Type, "Bearer") {
		return BusinessAccount{}, "", ErrDenied
	}
	a, e := r.VerifyBearer(ctx, database, token.Access)
	return a, token.Access, e
}
