package oauth

import (
	"context"
	"evsys-back/entity"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	gokRedirect = "https://bat.example.com/api/auth/callback"
	gokResource = "https://bat.example.com"
	gokSecret   = "gok-client-secret-0123456789abcdef"
)

func gokClient() ClientConfig {
	return ClientConfig{
		ClientId:     "gok-pi",
		ClientName:   "GOK",
		Secret:       gokSecret,
		RedirectUris: []string{gokRedirect, "http://localhost:8080/api/auth/callback"},
		Resource:     gokResource + "/",
		FirstParty:   true,
	}
}

func gokAuthorize(f *fixture, redirectUri, resource string) (string, error) {
	return f.svc.Authorize(context.Background(), entity.OAuthAuthorizeRequest{
		ResponseType:        "code",
		ClientId:            "gok-pi",
		RedirectUri:         redirectUri,
		State:               "gs",
		CodeChallenge:       challenge(testVerifier),
		CodeChallengeMethod: "S256",
		Resource:            resource,
	})
}

// gokCode runs authorization and consent for the gok-pi client as user.
func gokCode(t *testing.T, f *fixture, user *entity.User) string {
	t.Helper()
	target, err := gokAuthorize(f, gokRedirect, gokResource)
	require.NoError(t, err)
	u, _ := url.Parse(target)
	require.Equal(t, "admin.example.com", u.Host, target)
	redirect, err := f.svc.Approve(context.Background(), u.Query().Get("request"), user)
	require.NoError(t, err)
	back, _ := url.Parse(redirect.RedirectUrl)
	require.Equal(t, "bat.example.com", back.Host)
	assert.Equal(t, "gs", back.Query().Get("state"))
	return back.Query().Get("code")
}

func gokTokens(t *testing.T, f *fixture, user *entity.User) *entity.OAuthTokenResponse {
	t.Helper()
	resp, err := f.svc.Token(context.Background(), entity.OAuthTokenRequest{
		GrantType: "authorization_code", Code: gokCode(t, f, user), RedirectUri: gokRedirect,
		CodeVerifier: testVerifier, ClientId: "gok-pi", ClientSecret: gokSecret,
	})
	require.NoError(t, err)
	return resp
}

func TestConfiguredClientFlow(t *testing.T) {
	ctx := context.Background()
	operator := &entity.User{Username: "op", Name: "Olga", Role: "operator", AccessLevel: 5}

	tests := []struct {
		name string
		user *entity.User
	}{
		{"admin", &entity.User{Username: "boss", Name: "Boss", Role: "admin", AccessLevel: 10}},
		{"operator", operator},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.db.SeedUser(tt.user)

			// the consent page learns the client is ours
			target, err := gokAuthorize(f, gokRedirect, "")
			require.NoError(t, err)
			u, _ := url.Parse(target)
			consent, err := f.svc.Consent(ctx, u.Query().Get("request"), tt.user)
			require.NoError(t, err)
			assert.True(t, consent.FirstParty)
			assert.True(t, consent.KnownClient)
			assert.Equal(t, "GOK", consent.ClientName)
			assert.Equal(t, gokResource, consent.Resource, "no resource asked: the client's own")

			resp := gokTokens(t, f, tt.user)
			assert.Equal(t, int64(3600), resp.ExpiresIn)

			info, err := f.svc.UserInfo(ctx, resp.AccessToken)
			require.NoError(t, err)
			assert.Equal(t, &entity.OAuthUserInfo{
				Sub: tt.user.Username, Username: tt.user.Username, Name: tt.user.Name,
				Role: tt.user.Role, AccessLevel: tt.user.AccessLevel,
			}, info)

			// refresh keeps the audience
			next, err := f.svc.Token(ctx, entity.OAuthTokenRequest{
				GrantType: "refresh_token", RefreshToken: resp.RefreshToken, ClientId: "gok-pi", ClientSecret: gokSecret,
			})
			require.NoError(t, err)
			_, err = f.svc.UserInfo(ctx, next.AccessToken)
			require.NoError(t, err)
			_, _, err = f.svc.VerifyAccessToken(ctx, next.AccessToken)
			assert.ErrorIs(t, err, entity.ErrInvalidToken)
		})
	}
}

func TestUserInfoRefuses(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		token func(t *testing.T, f *fixture) string
	}{
		{"mcp token", func(t *testing.T, f *fixture) string {
			return f.tokens(t, f.register(t, nil).ClientId).AccessToken
		}},
		{"demoted user", func(t *testing.T, f *fixture) string {
			token := gokTokens(t, f, f.admin).AccessToken
			f.admin.Role = "user"
			return token
		}},
		{"expired", func(t *testing.T, f *fixture) string {
			token := gokTokens(t, f, f.admin).AccessToken
			f.clock = f.clock.Add(time.Hour + time.Second)
			return token
		}},
		{"revoked", func(t *testing.T, f *fixture) string {
			resp := gokTokens(t, f, f.admin)
			require.NoError(t, f.svc.Revoke(ctx, resp.RefreshToken, "gok-pi", gokSecret))
			return resp.AccessToken
		}},
		{"refresh token", func(t *testing.T, f *fixture) string {
			return gokTokens(t, f, f.admin).RefreshToken
		}},
		{"garbage", func(t *testing.T, f *fixture) string { return "evsys_at_nothing" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			_, err := f.svc.UserInfo(ctx, tt.token(t, f))
			assert.ErrorIs(t, err, entity.ErrInvalidToken)
		})
	}
}

func TestMcpRefusesConfiguredClientToken(t *testing.T) {
	f := newFixture(t)
	resp := gokTokens(t, f, f.admin)
	_, _, err := f.svc.VerifyAccessToken(context.Background(), resp.AccessToken)
	assert.ErrorIs(t, err, entity.ErrInvalidToken)
}

func TestConfiguredClientAuthorizeErrors(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)

	tests := []struct {
		name        string
		clientId    string
		redirectUri string
		resource    string
		// direct is the error answered without a redirect, redirect the one
		// sent back to the client
		direct, redirect string
	}{
		{name: "unknown redirect", clientId: "gok-pi", redirectUri: "https://evil.example.com/cb", direct: "invalid_request"},
		{name: "other path", clientId: "gok-pi", redirectUri: "https://bat.example.com/other", direct: "invalid_request"},
		{name: "mcp resource", clientId: "gok-pi", redirectUri: gokRedirect, resource: f.svc.Resource(), redirect: "invalid_target"},
		{name: "mcp client asks for gok", clientId: f.register(t, nil).ClientId, redirectUri: testRedirect, resource: gokResource, redirect: "invalid_target"},
		{name: "loopback any port", clientId: "gok-pi", redirectUri: "http://localhost:9999/api/auth/callback"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, err := f.svc.Authorize(ctx, entity.OAuthAuthorizeRequest{
				ResponseType: "code", ClientId: tt.clientId, RedirectUri: tt.redirectUri, State: "s",
				CodeChallenge: challenge(testVerifier), CodeChallengeMethod: "S256", Resource: tt.resource,
			})
			if tt.direct != "" {
				assert.Equal(t, tt.direct, oauthCode(t, err))
				return
			}
			require.NoError(t, err)
			u, _ := url.Parse(target)
			assert.Equal(t, tt.redirect, u.Query().Get("error"), target)
		})
	}
}

func TestConfiguredClientTokenErrors(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		req  func(code string) entity.OAuthTokenRequest
		want string
	}{
		{"wrong secret", func(code string) entity.OAuthTokenRequest {
			return entity.OAuthTokenRequest{GrantType: "authorization_code", Code: code, CodeVerifier: testVerifier, ClientId: "gok-pi", ClientSecret: "wrong"}
		}, "invalid_client"},
		{"no secret", func(code string) entity.OAuthTokenRequest {
			return entity.OAuthTokenRequest{GrantType: "authorization_code", Code: code, CodeVerifier: testVerifier, ClientId: "gok-pi"}
		}, "invalid_client"},
		{"wrong redirect", func(code string) entity.OAuthTokenRequest {
			return entity.OAuthTokenRequest{GrantType: "authorization_code", Code: code, CodeVerifier: testVerifier, ClientId: "gok-pi", ClientSecret: gokSecret, RedirectUri: "http://localhost:8080/api/auth/callback"}
		}, "invalid_grant"},
		{"wrong verifier", func(code string) entity.OAuthTokenRequest {
			return entity.OAuthTokenRequest{GrantType: "authorization_code", Code: code, CodeVerifier: strings.Repeat("x", 50), ClientId: "gok-pi", ClientSecret: gokSecret}
		}, "invalid_grant"},
		{"mcp resource", func(code string) entity.OAuthTokenRequest {
			return entity.OAuthTokenRequest{GrantType: "authorization_code", Code: code, CodeVerifier: testVerifier, ClientId: "gok-pi", ClientSecret: gokSecret, Resource: "https://ev.example.com/api/v1/mcp"}
		}, "invalid_target"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			_, err := f.svc.Token(ctx, tt.req(gokCode(t, f, f.admin)))
			assert.Equal(t, tt.want, oauthCode(t, err))
		})
	}
}

func TestRegularUserGetsNoConfiguredClientCode(t *testing.T) {
	f := newFixture(t)
	target, err := gokAuthorize(f, gokRedirect, "")
	require.NoError(t, err)
	u, _ := url.Parse(target)
	driver := &entity.User{Username: "driver", Role: "user", AccessLevel: 1}
	consent, err := f.svc.Consent(context.Background(), u.Query().Get("request"), driver)
	require.NoError(t, err)
	assert.False(t, consent.CanApprove)
	_, err = f.svc.Approve(context.Background(), u.Query().Get("request"), driver)
	assert.ErrorIs(t, err, entity.ErrForbidden)
}

func TestClientConfigValidation(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(c *ClientConfig)
		ttl    time.Duration // zero: the client is left out
	}{
		{"valid", func(c *ClientConfig) {}, time.Hour},
		{"short ttl", func(c *ClientConfig) { c.AccessTokenTTL = 15 * time.Minute }, 15 * time.Minute},
		{"ttl capped", func(c *ClientConfig) { c.AccessTokenTTL = 3 * time.Hour }, time.Hour},
		{"no secret", func(c *ClientConfig) { c.Secret = "" }, 0},
		{"placeholder secret", func(c *ClientConfig) { c.Secret = "${GOK_OAUTH_CLIENT_SECRET}" }, 0},
		{"short secret", func(c *ClientConfig) { c.Secret = "short" }, 0},
		{"no id", func(c *ClientConfig) { c.ClientId = "" }, 0},
		{"dynamic prefix", func(c *ClientConfig) { c.ClientId = "mcp_gok" }, 0},
		{"no redirect", func(c *ClientConfig) { c.RedirectUris = nil }, 0},
		{"plain http redirect", func(c *ClientConfig) { c.RedirectUris = []string{"http://bat.example.com/cb"} }, 0},
		{"relative resource", func(c *ClientConfig) { c.Resource = "/gok" }, 0},
		{"mcp resource", func(c *ClientConfig) { c.Resource = "https://ev.example.com/api/v1/mcp" }, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := gokClient()
			tt.mutate(&c)
			f := newFixtureWith(t, []ClientConfig{c})
			got, ok := f.svc.clients[c.ClientId]
			if tt.ttl == 0 {
				assert.False(t, ok)
				assert.Empty(t, f.svc.resources)
				return
			}
			require.True(t, ok)
			assert.Equal(t, tt.ttl, got.accessTTL)
			assert.Equal(t, gokResource, got.resource)
		})
	}

	// a duplicate keeps the first entry
	second := gokClient()
	second.Resource = "https://other.example.com"
	f := newFixtureWith(t, []ClientConfig{gokClient(), second})
	assert.Equal(t, gokResource, f.svc.clients["gok-pi"].resource)
	assert.False(t, f.svc.resources["https://other.example.com"])

	// so does a second client for the same resource
	other := gokClient()
	other.ClientId = "other"
	f = newFixtureWith(t, []ClientConfig{gokClient(), other})
	assert.Contains(t, f.svc.clients, "gok-pi")
	assert.NotContains(t, f.svc.clients, "other")
}
