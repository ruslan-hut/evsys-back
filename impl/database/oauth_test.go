package database

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"evsys-back/entity"
	"evsys-back/impl/oauth"
	"io"
	"log/slog"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// The gok-pi sign-in against MongoDB: tokens keep their audience and client
// through a real round trip, and refresh, demotion and revocation act on the
// stored documents.
func TestOAuthConfiguredClientMongo(t *testing.T) {
	m := testMongo(t)
	ctx := context.Background()
	require.NoError(t, m.EnsureOAuthIndexes(ctx))
	seed(t, m, collectionUsers,
		entity.User{Username: "boss", Name: "Boss", Role: "admin", AccessLevel: 10},
		entity.User{Username: "op", Name: "Olga", Role: "operator", AccessLevel: 5},
	)

	const (
		redirect = "https://bat.test/api/auth/callback"
		resource = "https://bat.test"
		secret   = "gok-secret-0123456789abcdefghijklm"
		verifier = "a-long-enough-pkce-code-verifier-for-the-test-0123456789"
	)
	svc, err := oauth.New(oauth.Config{
		PublicUrl:       "https://evsys.test",
		FrontendUrl:     "https://front.test",
		AccessTokenTTL:  time.Hour,
		RefreshTokenTTL: 24 * time.Hour,
		Clients: []oauth.ClientConfig{{
			ClientId: "gok-pi", ClientName: "GOK", Secret: secret,
			RedirectUris: []string{redirect}, Resource: resource, FirstParty: true,
		}},
	}, m, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	sum := sha256.Sum256([]byte(verifier))
	signIn := func(t *testing.T, username string) *entity.OAuthTokenResponse {
		t.Helper()
		target, err := svc.Authorize(ctx, entity.OAuthAuthorizeRequest{
			ResponseType: "code", ClientId: "gok-pi", RedirectUri: redirect,
			CodeChallenge: base64.RawURLEncoding.EncodeToString(sum[:]), CodeChallengeMethod: "S256",
		})
		require.NoError(t, err)
		u, _ := url.Parse(target)
		user, err := m.GetUser(ctx, username)
		require.NoError(t, err)
		back, err := svc.Approve(ctx, u.Query().Get("request"), user)
		require.NoError(t, err)
		b, _ := url.Parse(back.RedirectUrl)
		resp, err := svc.Token(ctx, entity.OAuthTokenRequest{
			GrantType: "authorization_code", Code: b.Query().Get("code"), RedirectUri: redirect,
			CodeVerifier: verifier, ClientId: "gok-pi", ClientSecret: secret,
		})
		require.NoError(t, err)
		return resp
	}

	tests := []struct {
		username, role string
	}{
		{"boss", "admin"},
		{"op", "operator"},
	}
	for _, tt := range tests {
		t.Run(tt.username, func(t *testing.T) {
			resp := signIn(t, tt.username)

			stored, err := m.GetOAuthToken(ctx, tokenHash(resp.AccessToken))
			require.NoError(t, err)
			require.NotNil(t, stored)
			assert.Equal(t, resource, stored.Resource)
			assert.Equal(t, "gok-pi", stored.ClientId)

			info, err := svc.UserInfo(ctx, resp.AccessToken)
			require.NoError(t, err)
			assert.Equal(t, tt.role, info.Role)
			_, _, err = svc.VerifyAccessToken(ctx, resp.AccessToken)
			assert.ErrorIs(t, err, entity.ErrInvalidToken, "a gok token does not open MCP")

			next, err := svc.Token(ctx, entity.OAuthTokenRequest{
				GrantType: "refresh_token", RefreshToken: resp.RefreshToken, ClientId: "gok-pi", ClientSecret: secret,
			})
			require.NoError(t, err)
			_, err = svc.UserInfo(ctx, next.AccessToken)
			require.NoError(t, err)
		})
	}

	t.Run("demoted", func(t *testing.T) {
		resp := signIn(t, "op")
		_, err := m.col(collectionUsers).UpdateOne(ctx, bson.D{{Key: "username", Value: "op"}}, bson.D{{Key: "$set", Value: bson.D{{Key: "role", Value: "user"}}}})
		require.NoError(t, err)
		_, err = svc.UserInfo(ctx, resp.AccessToken)
		assert.ErrorIs(t, err, entity.ErrInvalidToken)
	})

	t.Run("revoked", func(t *testing.T) {
		resp := signIn(t, "boss")
		require.NoError(t, svc.Revoke(ctx, resp.AccessToken, "gok-pi", secret))
		_, err := svc.UserInfo(ctx, resp.AccessToken)
		assert.ErrorIs(t, err, entity.ErrInvalidToken)
		_, err = svc.Token(ctx, entity.OAuthTokenRequest{
			GrantType: "refresh_token", RefreshToken: resp.RefreshToken, ClientId: "gok-pi", ClientSecret: secret,
		})
		assert.Error(t, err)
	})
}

// tokenHash is how impl/oauth keys stored tokens.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
