package config

import (
	"fmt"
	"github.com/ilyakaznacheev/cleanenv"
	"log"
	"sync"
)

type Config struct {
	Env         string `yaml:"env" env-default:"local"`
	TimeZone    string `yaml:"time_zone" env-default:"Europe/Madrid"`
	LogRecords  int64  `yaml:"log_records" env-default:"0"`
	FirebaseKey string `yaml:"firebase_key" env-default:""`
	Listen      struct {
		Type     string `yaml:"type" env-default:"port"`
		BindIP   string `yaml:"bind_ip" env-default:"0.0.0.0"`
		Port     string `yaml:"port" env-default:"5000"`
		TLS      bool   `yaml:"tls_enabled" env-default:"false"`
		CertFile string `yaml:"cert_file" env-default:""`
		KeyFile  string `yaml:"key_file" env-default:""`
	} `yaml:"listen"`
	CentralSystem struct {
		Enabled bool   `yaml:"enabled" env-default:"false"`
		Url     string `yaml:"url" env-default:""`
		Token   string `yaml:"token" env-default:""`
	} `yaml:"central_system"`
	Mongo struct {
		Enabled  bool   `yaml:"enabled" env-default:"false"`
		Host     string `yaml:"host" env-default:"127.0.0.1"`
		Port     string `yaml:"port" env-default:"27017"`
		User     string `yaml:"user" env-default:"admin"`
		Password string `yaml:"password" env-default:"pass"`
		Database string `yaml:"database" env-default:""`
	} `yaml:"mongo"`
	Redsys struct {
		Enabled        bool   `yaml:"enabled" env-default:"false"`
		DisablePayment bool   `yaml:"disable_payment" env-default:"false"`
		MerchantCode   string `yaml:"merchant_code" env-default:""`
		Terminal       string `yaml:"terminal" env-default:"001"`
		SecretKey      string `yaml:"secret_key" env-default:""`
		RestApiUrl     string `yaml:"rest_api_url" env-default:"https://sis-t.redsys.es:25443/sis/rest/trataPeticionREST"`
		// FormUrl is the Redsys TPV Virtual entry (hosted card form) URL
		// that the browser POSTs to during the "add card" flow. Use the
		// production host in production and the sandbox host when testing.
		FormUrl string `yaml:"form_url" env-default:"https://sis-t.redsys.es:25443/sis/realizarPago"`
		// NotifyUrl is the publicly reachable URL of this backend's
		// POST /api/v1/payment/notify endpoint. Redsys hits it
		// server-to-server with the signed result of each authorization.
		// If empty, the add-card web flow will refuse to build a form.
		NotifyUrl string `yaml:"notify_url" env-default:""`
		Currency  string `yaml:"currency" env-default:"978"`
		ApiKey    string `yaml:"api_key" env-default:""`
	} `yaml:"redsys"`
	Brevo struct {
		Enabled    bool   `yaml:"enabled" env-default:"false"`
		ApiKey     string `yaml:"api_key" env-default:""`
		SenderName string `yaml:"sender_name" env-default:"EVSys Reports"`
		SenderMail string `yaml:"sender_email" env-default:"noreply@example.com"`
		ApiUrl     string `yaml:"api_url" env-default:"https://api.brevo.com/v3/smtp/email"`
	} `yaml:"brevo"`
	// Holded issues the invoices users ask for (impl/holded). The invoice queue
	// (impl/core/invoice.go) uses it; the key lives here only, never in the database.
	Holded struct {
		Enabled bool   `yaml:"enabled" env-default:"false"`
		ApiKey  string `yaml:"api_key" env-default:""`
		ApiUrl  string `yaml:"api_url" env-default:"https://api.holded.com/api/v2"`
		// Timeout bounds one request, in seconds.
		Timeout int `yaml:"timeout" env-default:"30"`
		// Document settings, empty until the accountant decides (task P-44).
		Tax          string `yaml:"tax" env-default:""`
		NumberLineId string `yaml:"number_line_id" env-default:""`
		TreasuryId   string `yaml:"treasury_id" env-default:""`
		Description  string `yaml:"description" env-default:""`
	} `yaml:"holded"`
	// OpenAI serves the AI analysis. The key lives here only, never in the
	// database; the analysis settings are edited in the admin UI.
	OpenAI struct {
		ApiKey string `yaml:"api_key" env-default:""`
		ApiUrl string `yaml:"api_url" env-default:"https://api.openai.com/v1"`
		// Timeout bounds one request, in seconds.
		Timeout int `yaml:"timeout" env-default:"300"`
	} `yaml:"openai"`
	// Gok reads the battery and PV data of the gok sites from the service API
	// of gok-cs (/api/svc/v1). The token lives here only.
	Gok struct {
		Enabled bool   `yaml:"enabled" env-default:"false"`
		Url     string `yaml:"url" env-default:""`
		Token   string `yaml:"token" env-default:""`
		// Timeout bounds one request, in seconds.
		Timeout int `yaml:"timeout" env-default:"5"`
	} `yaml:"gok"`
	// Nomadus gives the roaming tariffs of the public page /roaming-tariff
	// (its service API, /svc/v1). The token lives here only.
	Nomadus struct {
		Enabled bool   `yaml:"enabled" env-default:"false"`
		Url     string `yaml:"url" env-default:""`
		Token   string `yaml:"token" env-default:""`
		// Timeout bounds one request, in seconds; keep it under the 5 seconds
		// of a REST request.
		Timeout int `yaml:"timeout" env-default:"3"`
	} `yaml:"nomadus"`
	Mcp struct {
		Enabled bool `yaml:"enabled" env-default:"false"`
		// PublicUrl is the externally reachable origin of this backend, as MCP
		// clients see it (e.g. https://wattbrews.me). The MCP endpoint is
		// {PublicUrl}/api/v1/mcp and the OAuth issuer {PublicUrl}/api/v1/oauth.
		PublicUrl string `yaml:"public_url" env-default:""`
		// FrontendUrl is the evsys-front origin; the consent page lives at
		// {FrontendUrl}/oauth/authorize.
		FrontendUrl string `yaml:"frontend_url" env-default:""`
		// AccessTokenTTL is in minutes, RefreshTokenTTL in days.
		AccessTokenTTL  int `yaml:"access_token_ttl" env-default:"60"`
		RefreshTokenTTL int `yaml:"refresh_token_ttl" env-default:"30"`
		// RequestTimeout bounds one MCP request, in seconds. Reports over long
		// periods outrun the 5 second budget of the REST API.
		RequestTimeout int `yaml:"request_timeout" env-default:"60"`
		// Clients are fixed confidential clients of other services that sign
		// staff in with their EVSys accounts (gok-pi). Each is bound to its
		// own resource; a client without a secret is left out.
		Clients []OAuthClient `yaml:"clients"`
	} `yaml:"mcp"`
}

// OAuthClient is one entry of mcp.clients.
type OAuthClient struct {
	ClientId     string   `yaml:"client_id"`
	ClientName   string   `yaml:"client_name"`
	Secret       string   `yaml:"secret"`
	RedirectUris []string `yaml:"redirect_uris"`
	// Resource is the audience of the client's tokens, e.g.
	// https://bat.wattbrews.es.
	Resource   string `yaml:"resource"`
	FirstParty bool   `yaml:"first_party"`
	// AccessTokenTTL is in minutes, at most 60; 0 takes mcp.access_token_ttl.
	AccessTokenTTL int `yaml:"access_token_ttl"`
}

var instance *Config
var once sync.Once

func GetConfig(path string) *Config {
	var err error
	once.Do(func() {
		instance = &Config{}
		if err = cleanenv.ReadConfig(path, instance); err != nil {
			desc, _ := cleanenv.GetDescription(instance, nil)
			err = fmt.Errorf("%s; %s", err, desc)
			instance = nil
			log.Fatalf("config: %v", err)
		}
	})
	return instance
}
