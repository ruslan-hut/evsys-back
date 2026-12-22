package main

import (
	"context"
	"evsys-back/config"
	"evsys-back/impl/aireport"
	"evsys-back/impl/authenticator"
	"evsys-back/impl/brevo"
	"evsys-back/impl/central-system"
	"evsys-back/impl/core"
	"evsys-back/impl/database"
	databasemock "evsys-back/impl/database-mock"
	"evsys-back/impl/gok"
	"evsys-back/impl/holded"
	"evsys-back/impl/mail"
	"evsys-back/impl/nomadus"
	"evsys-back/impl/oauth"
	"evsys-back/impl/openai"
	"evsys-back/impl/redsys"
	"evsys-back/impl/reports"
	statusreader "evsys-back/impl/status-reader"
	"evsys-back/internal/api/http"
	"evsys-back/internal/firebase"
	"evsys-back/internal/lib/logger"
	"evsys-back/internal/lib/sl"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

var mongo *database.MongoDB
var mockDb *databasemock.MockDB

func main() {

	configPath := flag.String("conf", "config.yml", "path to config file")
	logPath := flag.String("log", "/var/log/wattbrews", "path to log file directory")
	flag.Parse()

	conf := config.GetConfig(*configPath)
	log, backLog := logger.SetupLogger(conf.Env, *logPath)
	backLogCtx, stopBackLog := context.WithCancel(context.Background())
	defer stopBackLog()

	var err error
	if conf.Mongo.Enabled {
		log.With(
			slog.String("host", conf.Mongo.Host),
			slog.String("db", conf.Mongo.Database),
		).Info("connecting to mongo")
		mongo, err = database.NewMongoClient(conf)
		if err != nil {
			log.Error("mongo client", sl.Err(err))
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = mongo.EnsureBackLogIndexes(ctx)
		cancel()
		if err != nil {
			log.Error("back_log indexes", sl.Err(err))
		}
		backLog.Start(backLogCtx, mongo)
	} else {
		log.Info("using mock db")
		mockDb = databasemock.NewMockDB()
	}

	var auth *authenticator.Authenticator
	if conf.Mongo.Enabled {
		auth = authenticator.New(log, mongo)
	} else {
		auth = authenticator.New(log, mockDb)
	}

	var rep *reports.Reports
	if conf.Mongo.Enabled {
		rep = reports.New(mongo, log)
	} else {
		rep = reports.New(mockDb, log)
	}

	var fb *firebase.Firebase
	if conf.FirebaseKey != "" {
		log.Info("firebase enabled")
		fb, err = firebase.New(conf.FirebaseKey)
		if err != nil {
			log.Error("firebase client", sl.Err(err))
			return
		}
		auth.SetFirebase(fb)
	}

	var coreHandler *core.Core
	if conf.Mongo.Enabled {
		coreHandler = core.New(log, mongo)
	} else {
		coreHandler = core.New(log, mockDb)
	}
	coreHandler.SetAuth(auth)
	coreHandler.SetReports(rep)

	planLocation, err := time.LoadLocation(conf.TimeZone)
	if err != nil {
		log.Error("time zone", slog.String("time_zone", conf.TimeZone), sl.Err(err))
		return
	}
	log.Info("payment plan time zone", slog.String("time_zone", planLocation.String()))
	coreHandler.SetPlanLocation(planLocation)

	if conf.CentralSystem.Enabled {
		log.With(
			slog.String("url", conf.CentralSystem.Url),
			sl.Secret("token", conf.CentralSystem.Token),
		).Info("connecting to central system")
		cs := centralsystem.NewCentralSystem(conf.CentralSystem.Url, conf.CentralSystem.Token)
		coreHandler.SetCentralSystem(cs)
	}

	if conf.Redsys.Enabled {
		log.With(
			slog.String("merchant_code", conf.Redsys.MerchantCode),
			slog.String("terminal", conf.Redsys.Terminal),
		).Info("initializing redsys client")
		redsysClient := redsys.NewClient(redsys.Config{
			MerchantCode: conf.Redsys.MerchantCode,
			Terminal:     conf.Redsys.Terminal,
			SecretKey:    conf.Redsys.SecretKey,
			RestApiUrl:   conf.Redsys.RestApiUrl,
			FormUrl:      conf.Redsys.FormUrl,
			NotifyUrl:    conf.Redsys.NotifyUrl,
			Currency:     conf.Redsys.Currency,
		}, log)
		coreHandler.SetRedsys(redsysClient)
		coreHandler.SetCurrency(conf.Redsys.Currency)
		if conf.Redsys.DisablePayment {
			log.Warn("payment processing disabled (test mode)")
			coreHandler.SetDisablePayment(true)
		}
		coreHandler.StartPaymentProcessor()
	}

	if conf.Holded.Enabled {
		log.With(sl.Secret("api_key", conf.Holded.ApiKey)).Info("initializing holded client, invoice queue on")
		coreHandler.SetInvoiceClient(holded.New(holded.Config{
			ApiKey:  conf.Holded.ApiKey,
			ApiUrl:  conf.Holded.ApiUrl,
			Timeout: time.Duration(conf.Holded.Timeout) * time.Second,
		}, log), core.InvoiceSettings{
			Tax:          conf.Holded.Tax,
			NumberLineId: conf.Holded.NumberLineId,
			TreasuryId:   conf.Holded.TreasuryId,
			Description:  conf.Holded.Description,
		})
	}

	if conf.Gok.Enabled {
		client, err := gok.New(gok.Config{
			Url:     conf.Gok.Url,
			Token:   conf.Gok.Token,
			Timeout: time.Duration(conf.Gok.Timeout) * time.Second,
		})
		if err != nil {
			log.Error("gok client, site energy off", sl.Err(err))
		} else {
			log.With(slog.String("url", conf.Gok.Url), sl.Secret("token", conf.Gok.Token)).Info("site energy from gok-cs on")
			coreHandler.SetGok(client)
		}
	}

	if conf.Nomadus.Enabled {
		client, err := nomadus.New(nomadus.Config{
			Url:     conf.Nomadus.Url,
			Token:   conf.Nomadus.Token,
			Timeout: time.Duration(conf.Nomadus.Timeout) * time.Second,
		}, log)
		if err != nil {
			log.Error("nomadus client, roaming tariffs off", sl.Err(err))
		} else {
			log.With(slog.String("url", conf.Nomadus.Url), sl.Secret("token", conf.Nomadus.Token)).Info("roaming tariffs from nomadus on")
			coreHandler.SetNomadus(client)
		}
	}

	var mailService *mail.Service
	var mailSender aireport.Sender
	if conf.Brevo.Enabled {
		log.With(
			slog.String("sender", conf.Brevo.SenderMail),
			sl.Secret("api_key", conf.Brevo.ApiKey),
		).Info("initializing brevo mail client")
		brevoClient := brevo.New(brevo.Config{
			ApiKey:     conf.Brevo.ApiKey,
			SenderName: conf.Brevo.SenderName,
			SenderMail: conf.Brevo.SenderMail,
			ApiUrl:     conf.Brevo.ApiUrl,
		}, log)
		var mailRepo mail.Repository
		if conf.Mongo.Enabled {
			mailRepo = mongo
		} else {
			mailRepo = mockDb
		}
		mailService = mail.New(mailRepo, rep, brevoClient, log)
		coreHandler.SetMailService(mailService)
		mailService.Start()
		mailSender = brevoClient
	}

	// AI analysis: the settings page works without a key, the runs need one
	log.With(
		slog.Bool("openai_key", conf.OpenAI.ApiKey != ""),
		slog.Bool("mail", mailSender != nil),
	).Info("initializing ai report service")
	openaiClient := openai.New(openai.Config{
		ApiKey:  conf.OpenAI.ApiKey,
		ApiUrl:  conf.OpenAI.ApiUrl,
		Timeout: time.Duration(conf.OpenAI.Timeout) * time.Second,
	}, log)
	var aiRepo aireport.Repository
	if conf.Mongo.Enabled {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = mongo.EnsureAIReportIndexes(ctx)
		cancel()
		if err != nil {
			log.Error("ai report indexes", sl.Err(err))
		}
		aiRepo = mongo
	} else {
		aiRepo = mockDb
	}
	aiReportService := aireport.New(aiRepo, openaiClient, mailSender, log)
	coreHandler.SetAIReportService(aiReportService)
	aiReportService.Start()

	// MCP endpoint and the OAuth server guarding it; the interface stays nil
	// when disabled, which keeps the routes out
	var oauthService http.OAuth
	if conf.Mcp.Enabled {
		var oauthRepo oauth.Repository
		if conf.Mongo.Enabled {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err = mongo.EnsureOAuthIndexes(ctx)
			cancel()
			if err != nil {
				log.Error("oauth indexes", sl.Err(err))
				return
			}
			oauthRepo = mongo
		} else {
			oauthRepo = mockDb
		}
		service, err := oauth.New(oauth.Config{
			PublicUrl:       conf.Mcp.PublicUrl,
			FrontendUrl:     conf.Mcp.FrontendUrl,
			AccessTokenTTL:  time.Duration(conf.Mcp.AccessTokenTTL) * time.Minute,
			RefreshTokenTTL: time.Duration(conf.Mcp.RefreshTokenTTL) * 24 * time.Hour,
			Clients:         oauthClients(conf.Mcp.Clients),
		}, oauthRepo, log)
		if err != nil {
			log.Error("mcp oauth", sl.Err(err))
			return
		}
		log.With(
			slog.String("endpoint", service.Resource()),
			slog.String("issuer", service.Issuer()),
			slog.String("consent", conf.Mcp.FrontendUrl),
		).Info("mcp server enabled")
		oauthService = service
	}

	server := http.NewServer(conf, log, coreHandler, oauthService)
	if conf.Mongo.Enabled {
		server.SetStatusReader(statusreader.New(log, mongo))
	}

	// Graceful shutdown setup
	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)

	// Start server in goroutine
	go func() {
		if err := server.Start(); err != nil {
			log.Error("server start", sl.Err(err))
		}
	}()

	log.Info("server started", slog.String("port", conf.Listen.Port))

	// Wait for shutdown signal
	<-shutdown
	log.Info("shutting down...")

	// Stop payment processor
	coreHandler.StopPaymentProcessor()

	// Stop mail scheduler
	if mailService != nil {
		mailService.Stop()
	}
	aiReportService.Stop()

	// Create shutdown context with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Shutdown server
	if err := server.Shutdown(ctx); err != nil {
		log.Error("server shutdown", sl.Err(err))
	}

	// Close MongoDB connection
	if mongo != nil {
		stopBackLog()
		backLog.Wait()
		if err := mongo.Close(); err != nil {
			log.Error("mongodb close", sl.Err(err))
		} else {
			log.Info("mongodb connection closed")
		}
	}

	log.Info("shutdown complete")
}

func oauthClients(list []config.OAuthClient) []oauth.ClientConfig {
	clients := make([]oauth.ClientConfig, 0, len(list))
	for _, c := range list {
		clients = append(clients, oauth.ClientConfig{
			ClientId:       c.ClientId,
			ClientName:     c.ClientName,
			Secret:         c.Secret,
			RedirectUris:   c.RedirectUris,
			Resource:       c.Resource,
			FirstParty:     c.FirstParty,
			AccessTokenTTL: time.Duration(c.AccessTokenTTL) * time.Minute,
		})
	}
	return clients
}
