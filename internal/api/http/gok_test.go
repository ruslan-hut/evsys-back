package http

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const toolsList = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

// postBasic posts a form with the client credentials in HTTP Basic, as a
// confidential client such as gok-cs does.
func postBasic(t *testing.T, endpoint string, form url.Values, clientId, secret string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(clientId), url.QueryEscape(secret))
	resp, err := noRedirect.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, data
}

// gokCode runs the gok-pi authorization and consent as the user with
// apiToken and returns the authorization code.
func gokCode(t *testing.T, srvUrl, apiToken string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {gokClientId},
		"redirect_uri":          {gokRedirect},
		"state":                 {"g1"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"resource":              {gokResource},
	}
	resp, _ := do(t, http.MethodGet, srvUrl+"/api/v1/oauth/authorize?"+q.Encode(), "", "", "")
	require.Equal(t, http.StatusFound, resp.StatusCode)
	consentUrl, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	requestId := consentUrl.Query().Get("request")

	resp, body := do(t, http.MethodGet, srvUrl+"/api/v1/oauth/requests/"+requestId, apiToken, "", "")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	consent := decode(t, body)
	assert.Equal(t, true, consent["first_party"])
	assert.Equal(t, "GOK", consent["client_name"])

	resp, body = do(t, http.MethodPost, srvUrl+"/api/v1/oauth/requests/"+requestId+"/approve", apiToken, "", "")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	back, err := url.Parse(decode(t, body)["redirect_url"].(string))
	require.NoError(t, err)
	require.Equal(t, "bat.test", back.Host)
	assert.Equal(t, "g1", back.Query().Get("state"))
	return back.Query().Get("code")
}

func codeForm(code string) url.Values {
	return url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {gokRedirect},
		"code_verifier": {verifier},
	}
}

func gokSignIn(t *testing.T, srvUrl, apiToken string) map[string]any {
	t.Helper()
	resp, body := postBasic(t, srvUrl+"/api/v1/oauth/token", codeForm(gokCode(t, srvUrl, apiToken)), gokClientId, gokSecret)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	return decode(t, body)
}

func TestGokSignInUserInfo(t *testing.T) {
	srv := newMcpTestServer(t, true)
	tests := []struct {
		name, apiToken, username, role string
		level                          float64
	}{
		{"admin", adminApiToken, "boss", "admin", 10},
		{"operator", operatorApiToken, "op", "operator", 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens := gokSignIn(t, srv.URL, tt.apiToken)
			assert.Equal(t, float64(3600), tokens["expires_in"])

			resp, body := do(t, http.MethodGet, srv.URL+"/api/v1/oauth/userinfo", tokens["access_token"].(string), "", "")
			require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
			assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
			info := decode(t, body)
			assert.Equal(t, tt.username, info["username"])
			assert.Equal(t, tt.username, info["sub"])
			assert.Equal(t, tt.role, info["role"])
			assert.Equal(t, tt.level, info["access_level"])

			// the gok token does not open MCP
			resp, _ = do(t, http.MethodPost, srv.URL+"/api/v1/mcp", tokens["access_token"].(string), "application/json", toolsList)
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		})
	}
}

func TestGokUserInfoUnauthorized(t *testing.T) {
	srv := newMcpTestServer(t, true)

	// an MCP token of the same admin
	sum := sha256.Sum256([]byte(verifier))
	resp, body := do(t, http.MethodPost, srv.URL+"/api/v1/oauth/register", "", "application/json",
		`{"client_name":"Claude Code","redirect_uris":["http://localhost:4567/callback"],"token_endpoint_auth_method":"none"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
	mcpClient := decode(t, body)["client_id"].(string)
	resp, _ = do(t, http.MethodGet, srv.URL+"/api/v1/oauth/authorize?"+url.Values{
		"response_type": {"code"}, "client_id": {mcpClient}, "redirect_uri": {"http://localhost:4567/callback"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}.Encode(), "", "", "")
	require.Equal(t, http.StatusFound, resp.StatusCode)
	consentUrl, _ := url.Parse(resp.Header.Get("Location"))
	resp, body = do(t, http.MethodPost, srv.URL+"/api/v1/oauth/requests/"+consentUrl.Query().Get("request")+"/approve", adminApiToken, "", "")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	back, _ := url.Parse(decode(t, body)["redirect_url"].(string))
	resp, body = do(t, http.MethodPost, srv.URL+"/api/v1/oauth/token", "", "application/x-www-form-urlencoded", url.Values{
		"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")}, "code_verifier": {verifier}, "client_id": {mcpClient},
	}.Encode())
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	mcpToken := decode(t, body)["access_token"].(string)

	revoked := gokSignIn(t, srv.URL, adminApiToken)
	resp, _ = postBasic(t, srv.URL+"/api/v1/oauth/revoke", url.Values{"token": {revoked["refresh_token"].(string)}}, gokClientId, gokSecret)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	tests := []struct {
		name, token, wantError string
	}{
		{"no token", "", "invalid_token"},
		{"mcp token", mcpToken, "invalid_token"},
		{"api token", adminApiToken, "invalid_token"},
		{"revoked", revoked["access_token"].(string), "invalid_token"},
		{"refresh token", gokSignIn(t, srv.URL, adminApiToken)["refresh_token"].(string), "invalid_token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := do(t, http.MethodGet, srv.URL+"/api/v1/oauth/userinfo", tt.token, "", "")
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
			assert.True(t, strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer "), resp.Header.Get("WWW-Authenticate"))
			assert.Equal(t, tt.wantError, decode(t, body)["error"])
		})
	}

	// the MCP token still passes the MCP bearer check
	resp, _ = do(t, http.MethodPost, srv.URL+"/api/v1/mcp", mcpToken, "application/json", toolsList)
	assert.NotEqual(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestGokTokenErrors(t *testing.T) {
	srv := newMcpTestServer(t, true)
	tests := []struct {
		name, secret, redirectUri, wantError string
		status                               int
	}{
		{"wrong secret", "wrong", gokRedirect, "invalid_client", http.StatusUnauthorized},
		{"no secret", "", gokRedirect, "invalid_client", http.StatusUnauthorized},
		{"wrong redirect", gokSecret, "https://bat.test/other", "invalid_grant", http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := codeForm(gokCode(t, srv.URL, adminApiToken))
			form.Set("redirect_uri", tt.redirectUri)
			var resp *http.Response
			var body []byte
			if tt.secret == "" {
				form.Set("client_id", gokClientId)
				resp, body = do(t, http.MethodPost, srv.URL+"/api/v1/oauth/token", "", "application/x-www-form-urlencoded", form.Encode())
			} else {
				resp, body = postBasic(t, srv.URL+"/api/v1/oauth/token", form, gokClientId, tt.secret)
			}
			assert.Equal(t, tt.status, resp.StatusCode, string(body))
			assert.Equal(t, tt.wantError, decode(t, body)["error"])
		})
	}

	// an unregistered redirect is refused without redirecting
	resp, body := do(t, http.MethodGet, srv.URL+"/api/v1/oauth/authorize?"+url.Values{
		"response_type": {"code"}, "client_id": {gokClientId}, "redirect_uri": {"https://evil.test/cb"},
		"code_challenge": {"x"}, "code_challenge_method": {"S256"},
	}.Encode(), "", "", "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("Location"))
	assert.Contains(t, string(body), "redirect_uri")
}
