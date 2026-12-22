package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"evsys-back/entity"
	"evsys-back/impl/mail"
	"evsys-back/internal/lib/sl"
	"evsys-back/internal/lib/validate"
	"fmt"
	"log/slog"
	"net/url"
	"runtime/debug"
	"sort"
	"strconv"
	"sync"
	"time"
)

const (
	MaxAccessLevel              int = 10
	NormalizedMeterValuesLength     = 60
	subSystemReports                = "reports"
	maxRetryAttempts                = 4

	// paymentInFlight is how long an open payment order counts as a Redsys
	// request still running (they time out after 30s); older open orders are
	// closed as unanswered and the payment is sent again.
	paymentInFlight = 2 * time.Minute
	// settleTimeout bounds how long starting a session waits for the user's
	// pending payments to be answered.
	settleTimeout = 15 * time.Second
	// debtRetryGap is how long an old unpaid session rests after a charge
	// attempt before it is collected again.
	debtRetryGap = 24 * time.Hour
)

var retryDelays = []time.Duration{
	1 * time.Hour,
	24 * time.Hour,
	7 * 24 * time.Hour,
	30 * 24 * time.Hour,
}

type Core struct {
	repo                 Repository
	auth                 Authenticator
	cs                   CentralSystem
	reports              Reports
	redsys               RedsysClient
	mail                 MailService
	aiReport             AIReportService
	currency             string
	disablePayment       bool
	paymentLocks         sync.Map
	invoices             InvoiceClient
	gok                  GokClient
	nomadus              NomadusClient
	invoiceSettings      InvoiceSettings
	invoiceUnsaved       sync.Map // transaction id -> Holded invoice id, progress not saved
	stopPaymentProcessor chan struct{}
	planLocation         *time.Location
	log                  *slog.Logger
}

// MailService is the optional dependency that sends report emails on demand.
type MailService interface {
	SendNow(ctx context.Context, sub *entity.MailSubscription) error
	SendTest(ctx context.Context, to string) error
	SendPaymentWarning(ctx context.Context, to string, w entity.PaymentWarning) error
	SendTransaction(ctx context.Context, to string, t entity.TransactionMail) error
}

// RedsysClient interface for Redsys operations
type RedsysClient interface {
	Capture(ctx context.Context, req CaptureRequest) (*CaptureResponse, error)
	Cancel(ctx context.Context, req CaptureRequest) (*CaptureResponse, error)
	Preauthorize(ctx context.Context, req PreauthorizeRequest) (*CaptureResponse, error)
	Pay(ctx context.Context, req PayRequest) (*CaptureResponse, error)
	Refund(ctx context.Context, req RefundRequest) (*CaptureResponse, error)
	// BuildEntryForm signs a Redsys TPV Virtual hosted-form payload for
	// the web "add card" redirect flow. Used by POST /payment/order
	// when mode == "web".
	BuildEntryForm(req EntryFormRequest) (*EntryFormResponse, error)
	// VerifyNotification authenticates an inbound Redsys notification.
	// merchantParams is the encoded Ds_MerchantParameters as received and
	// orderNumber the Ds_Order it decodes to. Returns nil when the
	// signature matches the merchant secret.
	VerifyNotification(merchantParams, signature, orderNumber string) error
}

// EntryFormRequest asks the Redsys adapter for a signed hosted-form
// payload. UrlOk / UrlKo come from the browser (so the same backend
// can serve multiple frontends / environments).
type EntryFormRequest struct {
	OrderNumber string
	Amount      int
	Description string
	UrlOk       string
	UrlKo       string
	Language    string
}

// EntryFormResponse is what the frontend needs to auto-submit an HTML
// form to the Redsys TPV Virtual entry point.
type EntryFormResponse struct {
	FormUrl            string
	SignatureVersion   string
	MerchantParameters string
	Signature          string
}

// CaptureRequest for Redsys capture operations
type CaptureRequest struct {
	OrderNumber       string
	Amount            int
	AuthorizationCode string
}

// CaptureResponse from Redsys operations
type CaptureResponse struct {
	Success           bool
	ResponseCode      string
	AuthorizationCode string
	ErrorCode         string
	ErrorMessage      string
	// Extended fields populated by Pay/Refund for payment processing
	MerchantIdentifier string
	CofTxnid           string
	CardBrand          string
	CardCountry        string
	ExpiryDate         string
	Order              string
	Amount             string
	Currency           string
	TransactionType    string
	Date               string
	Hour               string
}

// PreauthorizeRequest for Redsys MIT preauthorization
type PreauthorizeRequest struct {
	OrderNumber string
	Amount      int
	CardToken   string
	CofTid      string // Network transaction ID from initial authorization
}

// PayRequest for Redsys MIT direct payment (transaction type "0")
type PayRequest struct {
	OrderNumber string
	Amount      int
	CardToken   string // DS_MERCHANT_IDENTIFIER
	CofTid      string // DS_MERCHANT_COF_TXNID
}

// RefundRequest for Redsys refund (transaction type "3")
type RefundRequest struct {
	OrderNumber string
	Amount      int
}

func New(log *slog.Logger, repo Repository) *Core {
	return &Core{
		repo:         repo,
		planLocation: time.UTC,
		log:          log.With(sl.Module("impl.core")),
	}
}

// SetPlanLocation sets the time zone payment plan windows are read in. It must
// match evsys's time_zone, which picks the plan a session is billed on.
func (c *Core) SetPlanLocation(location *time.Location) {
	c.planLocation = location
}

func (c *Core) SetAuth(auth Authenticator) {
	c.auth = auth
}

func (c *Core) SetCentralSystem(cs CentralSystem) {
	c.cs = cs
}

func (c *Core) SetReports(reports Reports) {
	c.reports = reports
}

func (c *Core) SetRedsys(redsys RedsysClient) {
	c.redsys = redsys
}

func (c *Core) SetCurrency(currency string) {
	c.currency = currency
}

func (c *Core) SetDisablePayment(disable bool) {
	c.disablePayment = disable
}

func (c *Core) SetMailService(m MailService) {
	c.mail = m
}

// ListMailSubscriptions returns all mail subscriptions (admin only).
func (c *Core) ListMailSubscriptions(ctx context.Context, author *entity.User) ([]*entity.MailSubscription, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	subs, err := c.repo.ListMailSubscriptions(ctx)
	if err != nil {
		return nil, err
	}
	for _, sub := range subs {
		sub.Normalize()
	}
	return subs, nil
}

// GetPaymentRetryQueue returns all active payment retry records enriched with
// transaction summary fields for the admin preview (admin only).
func (c *Core) GetPaymentRetryQueue(ctx context.Context, author *entity.User) ([]*entity.PaymentRetryView, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	retries, err := c.repo.GetAllPaymentRetries(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]*entity.PaymentRetryView, 0, len(retries))
	for _, r := range retries {
		view := &entity.PaymentRetryView{
			TransactionId: r.TransactionId,
			Attempt:       r.Attempt,
			MaxAttempts:   maxRetryAttempts,
			NextRetryTime: r.NextRetryTime,
			LastError:     r.LastError,
			CreatedAt:     r.CreatedAt,
			UpdatedAt:     r.UpdatedAt,
		}
		if tx, e := c.repo.GetTransaction(ctx, r.TransactionId); e == nil && tx != nil {
			view.ChargePointId = tx.ChargePointId
			view.Username = tx.Username
			view.PaymentAmount = tx.PaymentAmount
			if !tx.TimeStart.IsZero() {
				ts := tx.TimeStart
				view.TimeStart = &ts
			}
		}
		views = append(views, view)
	}
	return views, nil
}

// SaveMailSubscription creates or updates a mail subscription (admin only). An
// update that omits the report type or language keeps the stored ones, so a
// client unaware of them cannot turn an AI subscription into a statistic one.
func (c *Core) SaveMailSubscription(ctx context.Context, author *entity.User, sub *entity.MailSubscription) (*entity.MailSubscription, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	if sub.Id != "" && (sub.Report == "" || sub.Language == "" || sub.LocationIds == nil) {
		stored, err := c.repo.GetMailSubscription(ctx, sub.Id)
		if err != nil {
			return nil, err
		}
		if stored == nil {
			return nil, fmt.Errorf("subscription %w", entity.ErrNotFound)
		}
		if sub.Report == "" {
			sub.Report = stored.Report
		}
		if sub.Language == "" {
			sub.Language = stored.Language
		}
		// absent keeps the stored locations; an empty list means all
		if sub.LocationIds == nil {
			sub.LocationIds = stored.LocationIds
		}
	}
	sub.Normalize()
	if !sub.IsAIAnalysis() && (sub.Period == "" || sub.UserGroup == "") {
		return nil, fmt.Errorf("a statistic report needs a period and a user group")
	}
	return c.repo.SaveMailSubscription(ctx, sub)
}

// DeleteMailSubscription removes a mail subscription (admin only).
func (c *Core) DeleteMailSubscription(ctx context.Context, author *entity.User, id string) error {
	if err := c.requirePowerUser(author); err != nil {
		return err
	}
	return c.repo.DeleteMailSubscription(ctx, id)
}

// SendTestMail dispatches a minimal diagnostic email to verify Brevo
// credentials and sender verification. Admin-only.
func (c *Core) SendTestMail(ctx context.Context, author *entity.User, to string) error {
	if err := c.requirePowerUser(author); err != nil {
		return err
	}
	if c.mail == nil {
		return fmt.Errorf("mail service not configured")
	}
	if to == "" {
		return fmt.Errorf("recipient email is required")
	}
	return c.mail.SendTest(ctx, to)
}

// transactionReceiptData loads a transaction and the charge point descriptors
// that decorate it, enforcing ownership along the way.
//
// Unlike GetTransaction, which only gates on the charge point's access level,
// this enforces ownership: a regular user may only reach a session started with
// one of their own tags. Without that check any authenticated user could
// exfiltrate another user's session — including their username and card
// details — by mailing or downloading it.
func (c *Core) transactionReceiptData(ctx context.Context, author *entity.User, transactionId int) (entity.TransactionMail, error) {
	transaction, err := c.repo.GetTransaction(ctx, transactionId)
	if err != nil {
		return entity.TransactionMail{}, err
	}
	if transaction == nil {
		return entity.TransactionMail{}, fmt.Errorf("transaction %w", entity.ErrNotFound)
	}

	if !author.IsPowerUser() {
		if transaction.UserTag == nil || transaction.UserTag.UserId != author.UserId {
			return entity.TransactionMail{}, fmt.Errorf("access denied: insufficient permissions")
		}
	}

	data := entity.TransactionMail{Transaction: transaction}
	// The charge point lookup is decorative: a missing or out-of-level station
	// must not block the receipt, so failures degrade to an id-only document.
	chargePoint, err := c.repo.GetChargePoint(ctx, author.AccessLevel, transaction.ChargePointId)
	if err == nil && chargePoint != nil {
		data.ChargePointTitle = chargePoint.Title
		data.ChargePointAddress = chargePoint.Address
	}
	return data, nil
}

// SendTransactionMail emails the full data of a single charging session to an
// arbitrary address.
func (c *Core) SendTransactionMail(ctx context.Context, author *entity.User, transactionId int, to string) error {
	if c.mail == nil {
		return fmt.Errorf("mail service not configured")
	}
	if !validate.Email(to) {
		return fmt.Errorf("valid recipient email is required")
	}

	data, err := c.transactionReceiptData(ctx, author, transactionId)
	if err != nil {
		return err
	}
	return c.mail.SendTransaction(ctx, to, data)
}

// GetTransactionReceipt renders the printable receipt for a single charging
// session. It shares the mail template so the printed document and the emailed
// one cannot drift, and does not require a configured mail provider.
func (c *Core) GetTransactionReceipt(ctx context.Context, author *entity.User, transactionId int) (string, error) {
	data, err := c.transactionReceiptData(ctx, author, transactionId)
	if err != nil {
		return "", err
	}
	return mail.RenderTransaction(data), nil
}

// SendMailSubscriptionNow triggers an immediate report email for a subscription.
func (c *Core) SendMailSubscriptionNow(ctx context.Context, author *entity.User, id string) error {
	if err := c.requirePowerUser(author); err != nil {
		return err
	}
	if c.mail == nil {
		return fmt.Errorf("mail service not configured")
	}
	sub, err := c.repo.GetMailSubscription(ctx, id)
	if err != nil {
		return err
	}
	if sub == nil {
		return fmt.Errorf("subscription %w", entity.ErrNotFound)
	}
	if sub.IsAIAnalysis() {
		if c.aiReport == nil {
			return fmt.Errorf("ai report service not configured")
		}
		return c.aiReport.SendTo(ctx, author.Username, sub)
	}
	return c.mail.SendNow(ctx, sub)
}

// normalizeOrderNumber pads order number to 12 digits with leading zeros
func normalizeOrderNumber(orderNumber string) string {
	var orderNum int
	_, _ = fmt.Sscanf(orderNumber, "%d", &orderNum)
	return fmt.Sprintf("%012d", orderNum)
}

// nextOrderNumber returns the order number to assign to a new payment order:
// one past the last stored order, or 1200 when there is none.
func (c *Core) nextOrderNumber(ctx context.Context) int {
	lastOrder, _ := c.repo.GetLastOrder(ctx)
	if lastOrder != nil {
		return lastOrder.Order + 1
	}
	return 1200
}

// runAsync runs fn in a new goroutine with panic recovery and a fresh 30s
// timeout context. name is used in the panic log message.
func (c *Core) runAsync(name string, fn func(ctx context.Context)) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				c.log.Error("panic in "+name, slog.Any("panic", r))
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		fn(ctx)
	}()
}

func (c *Core) requireAuth() error {
	if c.auth == nil {
		return fmt.Errorf("authenticator not set")
	}
	return nil
}

func (c *Core) requirePowerUser(author *entity.User) error {
	if c.auth == nil {
		return fmt.Errorf("authenticator not set")
	}
	if !author.IsPowerUser() {
		return fmt.Errorf("access denied: insufficient permissions")
	}
	return nil
}

func clearPassword(user *entity.User) *entity.User {
	if user != nil {
		user.Password = ""
	}
	return user
}

func (c *Core) GetConfig(ctx context.Context, name string) (any, error) {
	return c.repo.GetConfig(ctx, name)
}

// GetLog reads a log. A location in the filter narrows the logs whose records
// carry a charge point (sys, errors); the others ignore it without a lookup.
func (c *Core) GetLog(ctx context.Context, name string, filter *entity.LogFilter) (any, error) {
	if filter != nil && filter.LocationId != "" && (name == "sys" || name == "errors") {
		ids, err := c.chargePointScope(ctx, filter.ChargePointId, filter.LocationId)
		if err != nil {
			return nil, err
		}
		filter.ChargePointIds = ids
	}
	return c.repo.ReadLog(ctx, name, filter)
}

func (c *Core) AuthenticateByToken(ctx context.Context, token string) (*entity.User, error) {
	if err := c.requireAuth(); err != nil {
		return nil, err
	}
	user, err := c.auth.AuthenticateByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	return clearPassword(user), nil
}

func (c *Core) AuthenticateUser(ctx context.Context, username, password string) (*entity.User, error) {
	if err := c.requireAuth(); err != nil {
		return nil, err
	}
	user, err := c.auth.AuthenticateUser(ctx, username, password)
	if err != nil {
		return nil, err
	}
	return clearPassword(user), nil
}

func (c *Core) AddUser(ctx context.Context, user *entity.User) (*entity.User, error) {
	if err := c.requireAuth(); err != nil {
		return nil, err
	}
	err := c.auth.RegisterUser(ctx, user)
	if err != nil {
		return nil, err
	}
	return clearPassword(user), nil
}

func (c *Core) GetUser(ctx context.Context, author *entity.User, username string) (*entity.UserInfo, error) {
	if author.AccessLevel < 10 || username == "0000" { // user can get info about himself
		return c.repo.GetUserInfo(ctx, author.AccessLevel, author.Username)
	}
	return c.repo.GetUserInfo(ctx, author.AccessLevel, username)
}

func (c *Core) GetUsers(ctx context.Context, user *entity.User) ([]*entity.User, error) {
	if err := c.requireAuth(); err != nil {
		return nil, err
	}
	return c.auth.GetUsers(ctx, user)
}

func (c *Core) CreateUser(ctx context.Context, author *entity.User, user *entity.User) (*entity.User, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	err := c.auth.CreateUser(ctx, author, user)
	if err != nil {
		return nil, err
	}
	return clearPassword(user), nil
}

func (c *Core) UpdateUser(ctx context.Context, author *entity.User, username string, updates *entity.UserUpdate) (*entity.User, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	updated, err := c.auth.UpdateUser(ctx, author, username, updates)
	if err != nil {
		return nil, err
	}
	return clearPassword(updated), nil
}

func (c *Core) DeleteUser(ctx context.Context, author *entity.User, username string) error {
	if err := c.requirePowerUser(author); err != nil {
		return err
	}
	return c.auth.DeleteUser(ctx, author, username)
}

func (c *Core) UserTag(ctx context.Context, user *entity.User) (string, error) {
	if err := c.requireAuth(); err != nil {
		return "", err
	}
	if user == nil {
		return "", fmt.Errorf("user is nil")
	}
	return c.auth.GetUserTag(ctx, user)
}

func (c *Core) ListUserTags(ctx context.Context, author *entity.User) ([]*entity.UserTag, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	return c.auth.ListUserTags(ctx)
}

func (c *Core) GetUserTag(ctx context.Context, author *entity.User, idTag string) (*entity.UserTag, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	return c.auth.GetUserTagByIdTag(ctx, idTag)
}

func (c *Core) CreateUserTag(ctx context.Context, author *entity.User, tag *entity.UserTagCreate) (*entity.UserTag, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	return c.auth.CreateUserTag(ctx, tag)
}

func (c *Core) UpdateUserTag(ctx context.Context, author *entity.User, idTag string, updates *entity.UserTagUpdate) (*entity.UserTag, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	return c.auth.UpdateUserTag(ctx, idTag, updates)
}

func (c *Core) DeleteUserTag(ctx context.Context, author *entity.User, idTag string) error {
	if err := c.requirePowerUser(author); err != nil {
		return err
	}
	return c.auth.DeleteUserTag(ctx, idTag)
}

func (c *Core) GetLocations(ctx context.Context, accessLevel int) (any, error) {
	if accessLevel < MaxAccessLevel {
		return nil, fmt.Errorf("access denied")
	}
	return c.repo.GetLocations(ctx)
}

func (c *Core) GetChargePoints(ctx context.Context, accessLevel int, search string) (any, error) {
	list, err := c.repo.GetChargePoints(ctx, accessLevel, search)
	if err != nil {
		return nil, err
	}
	if list == nil {
		return nil, nil
	}
	// disable connectors if charge point is not operational
	for _, cp := range list {
		cp.CheckConnectorsStatus()
		if accessLevel < MaxAccessLevel {
			cp.HideSensitiveData()
		}
	}
	return list, nil
}

func (c *Core) GetChargePoint(ctx context.Context, accessLevel int, id string) (any, error) {
	cp, err := c.repo.GetChargePoint(ctx, accessLevel, id)
	if err != nil {
		return nil, err
	}
	if cp == nil {
		return nil, nil
	}
	// disable connectors if charge point is not operational
	cp.CheckConnectorsStatus()
	if accessLevel < MaxAccessLevel {
		cp.HideSensitiveData()
	}
	return cp, nil
}

// SaveChargePoint updates the editable fields of the charge point id (admin
// only); the body must be about that same charge point.
func (c *Core) SaveChargePoint(ctx context.Context, author *entity.User, id string, chargePoint *entity.ChargePoint) error {
	if err := c.requireAdmin(author); err != nil {
		return err
	}
	if chargePoint == nil {
		return fmt.Errorf("charge point is nil")
	}
	if chargePoint.Id != id {
		return fmt.Errorf("charge_point_id does not match the id in the path")
	}
	if chargePoint.AccessLevel > MaxAccessLevel {
		chargePoint.AccessLevel = MaxAccessLevel
	}
	if author.AccessLevel < chargePoint.AccessLevel {
		return fmt.Errorf("access denied")
	}
	return c.repo.UpdateChargePoint(ctx, author.AccessLevel, chargePoint)
}

func (c *Core) SendCommand(command *entity.CentralSystemCommand, user *entity.User) (any, error) {
	if c.cs == nil {
		return nil, fmt.Errorf("central system not set")
	}
	if command == nil {
		return nil, fmt.Errorf("command is nil")
	}
	err := c.auth.CommandAccess(user, command.FeatureName)
	if err != nil {
		return nil, err
	}
	if command.FeatureName == featureRemoteStop {
		if err = c.checkCommandStop(user, command); err != nil {
			return nil, err
		}
	}
	return c.cs.SendCommand(command), nil
}

func (c *Core) GetActiveTransactions(ctx context.Context, userId string) (any, error) {
	transactions, err := c.repo.GetActiveTransactions(ctx, userId)
	if err != nil {
		return nil, err
	}
	if transactions == nil {
		empty := make([]*entity.ChargeState, 0)
		return empty, nil
	}
	for _, t := range transactions {
		t.CheckState()
		t.MeterValues = NormalizeMeterValues(t.MeterValues, NormalizedMeterValuesLength)
	}
	return transactions, nil
}

func (c *Core) GetTransactions(ctx context.Context, userId, period string) (any, error) {
	transactions, err := c.repo.GetTransactions(ctx, userId, period)
	if err != nil {
		return nil, err
	}
	if transactions == nil {
		empty := make([]*entity.Transaction, 0)
		return empty, nil
	}
	for _, t := range transactions {
		t.MeterValues = NormalizeMeterValues(t.MeterValues, NormalizedMeterValuesLength)
	}
	return transactions, nil
}

func (c *Core) GetFilteredTransactions(ctx context.Context, user *entity.User, filter *entity.TransactionFilter) (any, error) {
	if !user.IsPowerUser() {
		return nil, fmt.Errorf("access denied: insufficient permissions")
	}
	if filter.LocationId != "" {
		ids, err := c.chargePointScope(ctx, filter.ChargePointId, filter.LocationId)
		if err != nil {
			return nil, err
		}
		filter.ChargePointIds = ids
	}
	transactions, err := c.repo.GetFilteredTransactions(ctx, filter)
	if err != nil {
		return nil, err
	}
	if transactions == nil {
		empty := make([]*entity.Transaction, 0)
		return empty, nil
	}
	for _, t := range transactions {
		t.MeterValues = NormalizeMeterValues(t.MeterValues, NormalizedMeterValuesLength)
	}
	return transactions, nil
}

// GetTransaction returns a session in full to its owner and to admins and
// operators. Anyone else may still look at a session on a shared station, but
// without its money and the identity of the user who charged (P-150).
func (c *Core) GetTransaction(ctx context.Context, user *entity.User, id int) (any, error) {
	if user == nil {
		return nil, fmt.Errorf("user is nil")
	}
	state, err := c.repo.GetTransactionState(ctx, user.UserId, user.AccessLevel, id)
	if err != nil {
		return nil, err
	}
	if state == nil {
		return nil, nil
	}
	if !user.IsPowerUser() {
		owner, err := c.isTransactionOwner(ctx, user, state)
		if err != nil {
			return nil, err
		}
		if !owner {
			state = redactForeignState(state)
		}
	}
	state.CheckState()
	state.MeterValues = NormalizeMeterValues(state.MeterValues, NormalizedMeterValuesLength)
	return state, nil
}

func (c *Core) GetRecentChargePoints(ctx context.Context, userId string) (any, error) {
	return c.repo.GetRecentUserChargePoints(ctx, userId)
}

func (c *Core) GetPaymentMethods(ctx context.Context, userId string) (any, error) {
	return c.repo.GetPaymentMethods(ctx, userId)
}

func (c *Core) SavePaymentMethod(ctx context.Context, user *entity.User, pm *entity.PaymentMethod) error {
	if user == nil {
		return fmt.Errorf("user is nil")
	}
	if pm == nil {
		return fmt.Errorf("payment method is nil")
	}
	pm.UserId = user.UserId
	pm.UserName = user.Username
	if err := c.repo.SavePaymentMethod(ctx, pm); err != nil {
		c.payLog(ctx, entity.LogLevelError, "method", "save payment method failed for user %s: %v", user.Username, err)
		return err
	}
	c.payLog(ctx, entity.LogLevelInfo, "method", "saved payment method for user %s (card %s)", user.Username, pm.Description)
	c.collectDebtsAsync(pm.UserId, pm.Identifier)
	return nil
}

func (c *Core) UpdatePaymentMethod(ctx context.Context, user *entity.User, pm *entity.PaymentMethod) error {
	if user == nil {
		return fmt.Errorf("user is nil")
	}
	if pm == nil {
		return fmt.Errorf("payment method is nil")
	}
	pm.UserId = user.UserId
	pm.UserName = user.Username
	if err := c.repo.UpdatePaymentMethod(ctx, pm); err != nil {
		c.payLog(ctx, entity.LogLevelError, "method", "update payment method failed for user %s: %v", user.Username, err)
		return err
	}
	c.payLog(ctx, entity.LogLevelInfo, "method", "updated payment method for user %s (card %s)", user.Username, pm.Description)
	return nil
}

func (c *Core) DeletePaymentMethod(ctx context.Context, user *entity.User, pm *entity.PaymentMethod) error {
	if user == nil {
		return fmt.Errorf("user is nil")
	}
	if pm == nil {
		return fmt.Errorf("payment method is nil")
	}
	// delete only methods, belonging to user that requested deletion
	pm.UserId = user.UserId
	if err := c.repo.DeletePaymentMethod(ctx, pm); err != nil {
		c.payLog(ctx, entity.LogLevelError, "method", "delete payment method failed for user %s: %v", user.Username, err)
		return err
	}
	c.payLog(ctx, entity.LogLevelInfo, "method", "deleted payment method for user %s (card %s)", user.Username, pm.Description)
	return nil
}

// GetInvoiceProfile returns the user's invoice profile. A user who never set
// one gets an empty profile with invoices off, not an error.
func (c *Core) GetInvoiceProfile(ctx context.Context, user *entity.User) (*entity.InvoiceProfile, error) {
	if user == nil {
		return nil, fmt.Errorf("user is nil")
	}
	p, err := c.repo.GetInvoiceProfile(ctx, user.UserId)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return &entity.InvoiceProfile{}, nil
	}
	return p, nil
}

// SaveInvoiceProfile stores the profile the user sent. The consent date is set
// when the user first consents and kept on later saves; turning invoices off
// keeps the entered data and the consent date, and DeleteInvoiceProfile
// removes everything.
func (c *Core) SaveInvoiceProfile(ctx context.Context, user *entity.User, req *entity.InvoiceProfileRequest) (*entity.InvoiceProfile, error) {
	if user == nil {
		return nil, fmt.Errorf("user is nil")
	}
	if req == nil {
		return nil, fmt.Errorf("invoice profile is nil")
	}
	now := time.Now().UTC()
	profile := &entity.InvoiceProfile{
		UserId:      user.UserId,
		Enabled:     req.Enabled,
		Kind:        req.Kind,
		Name:        req.Name,
		TaxId:       req.TaxId,
		Email:       req.Email,
		Address:     req.Address,
		City:        req.City,
		PostalCode:  req.PostalCode,
		Province:    req.Province,
		CountryCode: req.CountryCode,
		UpdatedAt:   now,
	}
	old, err := c.repo.GetInvoiceProfile(ctx, user.UserId)
	if err != nil {
		return nil, err
	}
	if old != nil {
		profile.ConsentAt = old.ConsentAt
	}
	if req.Enabled && req.Consent && profile.ConsentAt == nil {
		profile.ConsentAt = &now
	}
	if err = c.repo.SaveInvoiceProfile(ctx, profile); err != nil {
		return nil, err
	}
	return profile, nil
}

// DeleteInvoiceProfile removes the user's invoice profile with all its data.
func (c *Core) DeleteInvoiceProfile(ctx context.Context, user *entity.User) error {
	if user == nil {
		return fmt.Errorf("user is nil")
	}
	return c.repo.DeleteInvoiceProfile(ctx, user.UserId)
}

// WebOrderRequest carries the dynamic inputs for CreateWebOrder — the
// browser-provided return URLs and the language tag used by Redsys.
type WebOrderRequest struct {
	UrlOk    string
	UrlKo    string
	Language string
}

// CreateWebOrder persists a new PaymentOrder (via SetOrder) and returns
// the signed Redsys TPV Virtual hosted-form payload the browser needs
// to POST to the Redsys entry URL for the "add card" redirect flow.
//
// After the user completes card entry on Redsys, Redsys delivers the
// permanent card token server-to-server to POST /payment/notify, which
// the existing Notify → processNotifyResponse → processPaymentResponse
// chain already handles: orders with no TransactionId are treated as
// card enrollments and a fresh PaymentMethod is stored for the user.
//
// The Android/native flow does NOT go through this path and keeps
// using SetOrder directly.
func (c *Core) CreateWebOrder(ctx context.Context, user *entity.User, order *entity.PaymentOrder, req *WebOrderRequest) (*entity.PaymentOrder, *EntryFormResponse, error) {
	if c.redsys == nil {
		return nil, nil, fmt.Errorf("redsys client not configured")
	}
	if req == nil || req.UrlOk == "" || req.UrlKo == "" {
		return nil, nil, fmt.Errorf("url_ok and url_ko are required")
	}

	// Delegate order creation (auto-numbering, interrupted-order cleanup,
	// user binding, persistence) to the existing SetOrder logic.
	stored, err := c.SetOrder(ctx, user, order)
	if err != nil {
		return nil, nil, err
	}

	form, err := c.redsys.BuildEntryForm(EntryFormRequest{
		OrderNumber: normalizeOrderNumber(fmt.Sprintf("%d", stored.Order)),
		Amount:      stored.Amount,
		Description: stored.Description,
		UrlOk:       req.UrlOk,
		UrlKo:       req.UrlKo,
		Language:    req.Language,
	})
	if err != nil {
		return stored, nil, fmt.Errorf("build entry form: %w", err)
	}
	return stored, form, nil
}

func (c *Core) SetOrder(ctx context.Context, user *entity.User, order *entity.PaymentOrder) (*entity.PaymentOrder, error) {
	if user == nil {
		return nil, fmt.Errorf("user is nil")
	}
	if order == nil {
		return nil, fmt.Errorf("order is nil")
	}
	if order.Order == 0 {

		// if payment process was interrupted, find unclosed order and close it
		if order.TransactionId > 0 {
			continueOrder, _ := c.repo.GetPaymentOrderByTransaction(ctx, order.TransactionId)
			if continueOrder != nil {
				continueOrder.IsCompleted = true
				continueOrder.Result = "closed without response"
				continueOrder.TimeClosed = time.Now()
				_ = c.repo.SavePaymentOrder(ctx, continueOrder)
			}
		}

		order.Order = c.nextOrderNumber(ctx)
		order.TimeOpened = time.Now()
	}

	order.UserId = user.UserId
	order.UserName = user.Username

	err := c.repo.SavePaymentOrder(ctx, order)
	if err != nil {
		return nil, err
	}
	return order, nil
}

// WsRequest handler for requests made via websocket; user is who signed in
// on the connection.
func (c *Core) WsRequest(user *entity.User, request *entity.UserRequest) error {
	if c.cs == nil {
		return refuse(ErrStationUnavailable, "central system is not connected")
	}

	var command *entity.CentralSystemCommand

	switch request.Command {
	case entity.StartTransaction:
		// long enough to charge an unpaid previous session and hear back
		ctx, cancel := context.WithTimeout(context.Background(), settleTimeout+10*time.Second)
		err := c.validateStartTransactionPaymentMethod(ctx, request)
		cancel()
		if err != nil {
			return err
		}
		command = entity.NewCommandStartTransaction(request.ChargePointId, request.ConnectorId, request.Token)
	case entity.StopTransaction:
		ctx, cancel := context.WithTimeout(context.Background(), stopCheckTimeout)
		err := c.checkStopAccess(ctx, user, request.ChargePointId, request.ConnectorId, request.TransactionId)
		cancel()
		if err != nil {
			return err
		}
		command = entity.NewCommandStopTransaction(request.ChargePointId, request.ConnectorId, request.TransactionId)
	case entity.CheckStatus:
		return nil
	case entity.ListenTransaction:
		return nil
	case entity.StopListenTransaction:
		return nil
	case entity.ListenChargePoints:
		return nil
	case entity.ListenLog:
		return nil
	case entity.PingConnection:
		return nil
	default:
		return fmt.Errorf("unknown command %s", request.Command)
	}

	response := c.cs.SendCommand(command)
	if response.IsError() {
		return refuse(ErrStationUnavailable, "sending command to central system: %s", response.Info)
	}

	return nil
}

func (c *Core) MonthlyStats(ctx context.Context, user *entity.User, from, to time.Time, userGroup, locationId string) ([]any, error) {
	err := c.checkSubsystemAccess(user, subSystemReports)
	if err != nil {
		return nil, err
	}
	ids, err := c.chargePointScope(ctx, "", locationId)
	if err != nil {
		return nil, err
	}
	return c.reports.TotalsByMonth(ctx, from, to, userGroup, ids)
}

func (c *Core) UsersStats(ctx context.Context, user *entity.User, from, to time.Time, userGroup, locationId string) ([]any, error) {
	err := c.checkSubsystemAccess(user, subSystemReports)
	if err != nil {
		return nil, err
	}
	ids, err := c.chargePointScope(ctx, "", locationId)
	if err != nil {
		return nil, err
	}
	return c.reports.TotalsByUsers(ctx, from, to, userGroup, ids)
}

func (c *Core) ChargerStats(ctx context.Context, user *entity.User, from, to time.Time, userGroup, locationId string) ([]any, error) {
	err := c.checkSubsystemAccess(user, subSystemReports)
	if err != nil {
		return nil, err
	}
	ids, err := c.chargePointScope(ctx, "", locationId)
	if err != nil {
		return nil, err
	}
	return c.reports.TotalsByCharger(ctx, from, to, userGroup, ids)
}

func (c *Core) ExportStats(ctx context.Context, user *entity.User, from, to time.Time, userGroup, locationId string) ([]any, error) {
	err := c.checkSubsystemAccess(user, subSystemReports)
	if err != nil {
		return nil, err
	}
	ids, err := c.chargePointScope(ctx, "", locationId)
	if err != nil {
		return nil, err
	}
	return c.reports.TotalsByHour(ctx, from, to, userGroup, ids)
}

func (c *Core) PowerStatsReport(ctx context.Context, user *entity.User, from, to time.Time, chargePointId, locationId, userGroup, groupBy string) ([]*entity.PowerStats, error) {
	err := c.checkSubsystemAccess(user, subSystemReports)
	if err != nil {
		return nil, err
	}
	ids, err := c.chargePointScope(ctx, chargePointId, locationId)
	if err != nil {
		return nil, err
	}
	return c.reports.PowerStats(ctx, from, to, ids, userGroup, groupBy)
}

func (c *Core) StationUptimeReport(ctx context.Context, user *entity.User, from, to time.Time, chargePointId, locationId string) ([]*entity.StationUptime, error) {
	err := c.checkSubsystemAccess(user, subSystemReports)
	if err != nil {
		return nil, err
	}
	ids, err := c.chargePointScope(ctx, chargePointId, locationId)
	if err != nil {
		return nil, err
	}
	return c.reports.StationUptime(ctx, from, to, ids)
}

func (c *Core) StationStatusReport(ctx context.Context, user *entity.User, chargePointId, locationId string) ([]*entity.StationStatus, error) {
	err := c.checkSubsystemAccess(user, subSystemReports)
	if err != nil {
		return nil, err
	}
	ids, err := c.chargePointScope(ctx, chargePointId, locationId)
	if err != nil {
		return nil, err
	}
	return c.reports.StationStatus(ctx, ids)
}

// CreatePreauthorizationOrder creates a new preauthorization order and performs MIT preauthorization via Redsys
func (c *Core) CreatePreauthorizationOrder(ctx context.Context, user *entity.User, req *entity.PreauthorizationOrderRequest) (*entity.PreauthorizationOrderResponse, error) {
	if user == nil {
		return nil, fmt.Errorf("user is nil")
	}
	if req == nil {
		return nil, fmt.Errorf("request is nil")
	}
	if c.redsys == nil {
		return nil, fmt.Errorf("redsys client not configured")
	}

	// Generate order number based on last order
	lastOrder, _ := c.repo.GetLastPreauthorizationOrder(ctx)
	var orderNum int
	if lastOrder != nil {
		// Parse last order number and increment
		_, _ = fmt.Sscanf(lastOrder.OrderNumber, "%d", &orderNum)
		orderNum++
	} else {
		orderNum = 3000 // Start from 3000
	}
	orderNumber := fmt.Sprintf("%012d", orderNum)

	// Default transaction type to "1" (preauthorization) if not specified
	transactionType := req.TransactionType
	if transactionType == "" {
		transactionType = "1"
	}

	// Use currency from config, default to EUR (978) if not set
	currency := c.currency
	if currency == "" {
		currency = "978"
	}

	now := time.Now()
	preauth := &entity.Preauthorization{
		OrderNumber:         orderNumber,
		PreauthorizedAmount: req.Amount,
		Status:              entity.PreauthorizationStatusPending,
		TransactionId:       req.TransactionId,
		PaymentMethodId:     req.PaymentMethodId,
		UserId:              user.UserId,
		UserName:            user.Username,
		Currency:            currency,
		CreatedAt:           now,
		UpdatedAt:           now,
	}

	// Save initial preauthorization record
	err := c.repo.SavePreauthorization(ctx, preauth)
	if err != nil {
		return nil, fmt.Errorf("failed to save preauthorization: %w", err)
	}

	// Get payment method to retrieve CofTid for MIT transaction
	var cofTid string
	paymentMethods, err := c.repo.GetPaymentMethods(ctx, user.UserId)
	if err != nil {
		c.log.With(sl.Err(err)).Warn("failed to get payment methods for CofTid lookup")
	} else if paymentMethods != nil {
		for _, pm := range paymentMethods {
			if pm.Identifier == req.PaymentMethodId {
				cofTid = pm.CofTid
				break
			}
		}
	}

	// Call Redsys REST API for MIT preauthorization
	preauthorizeReq := PreauthorizeRequest{
		OrderNumber: orderNumber,
		Amount:      req.Amount,
		CardToken:   req.PaymentMethodId,
		CofTid:      cofTid,
	}

	resp, err := c.redsys.Preauthorize(ctx, preauthorizeReq)
	if err != nil {
		// Update preauthorization with error
		preauth.Status = entity.PreauthorizationStatusFailed
		preauth.ErrorMessage = err.Error()
		preauth.UpdatedAt = time.Now()
		if updateErr := c.repo.UpdatePreauthorization(ctx, preauth); updateErr != nil {
			c.log.With(sl.Err(updateErr)).Error("failed to update preauthorization after error")
		}
		return &entity.PreauthorizationOrderResponse{
			Order:           orderNum,
			Amount:          req.Amount,
			Description:     req.Description,
			TransactionType: transactionType,
			PaymentMethodId: req.PaymentMethodId,
			TransactionId:   req.TransactionId,
			Error:           err.Error(),
		}, nil
	}

	// Update preauthorization based on Redsys response
	if resp.Success {
		preauth.Status = entity.PreauthorizationStatusAuthorized
		preauth.AuthorizationCode = resp.AuthorizationCode
	} else {
		preauth.Status = entity.PreauthorizationStatusFailed
		preauth.ErrorCode = resp.ErrorCode
		preauth.ErrorMessage = resp.ErrorMessage
	}
	preauth.UpdatedAt = time.Now()

	if updateErr := c.repo.UpdatePreauthorization(ctx, preauth); updateErr != nil {
		c.log.With(sl.Err(updateErr)).Error("failed to update preauthorization after Redsys response")
	}

	response := &entity.PreauthorizationOrderResponse{
		Order:           orderNum,
		Amount:          req.Amount,
		Description:     req.Description,
		TransactionType: transactionType,
		PaymentMethodId: req.PaymentMethodId,
		TransactionId:   req.TransactionId,
	}

	if resp.Success {
		response.AuthorizationCode = resp.AuthorizationCode
	} else {
		response.Error = resp.ErrorMessage
		if response.Error == "" && resp.ErrorCode != "" {
			response.Error = fmt.Sprintf("Redsys error code: %s", resp.ErrorCode)
		}
	}

	return response, nil
}

// SavePreauthorization saves a preauthorization result from Redsys callback
func (c *Core) SavePreauthorization(ctx context.Context, user *entity.User, req *entity.PreauthorizationSaveRequest) error {
	if user == nil {
		return fmt.Errorf("user is nil")
	}
	if req == nil {
		return fmt.Errorf("request is nil")
	}

	// Normalize order number to 12-digit format
	orderNumber := normalizeOrderNumber(req.OrderNumber)
	preauth, err := c.repo.GetPreauthorization(ctx, orderNumber)
	if err != nil {
		return fmt.Errorf("failed to get preauthorization: %w", err)
	}
	if preauth == nil {
		return fmt.Errorf("preauthorization %w", entity.ErrNotFound)
	}

	// Verify user owns this preauthorization
	if preauth.UserId != user.UserId {
		return fmt.Errorf("access denied: preauthorization belongs to another user")
	}

	// Update preauthorization based on result
	switch req.Status {
	case "AUTHORIZED":
		preauth.Status = entity.PreauthorizationStatusAuthorized
	case "FAILED":
		preauth.Status = entity.PreauthorizationStatusFailed
	case "CANCELLED":
		preauth.Status = entity.PreauthorizationStatusCancelled
	default:
		preauth.Status = entity.PreauthorizationStatusFailed
	}

	preauth.AuthorizationCode = req.AuthorizationCode
	preauth.ErrorCode = req.ErrorCode
	preauth.ErrorMessage = req.ErrorMessage
	preauth.MerchantData = req.MerchantData
	preauth.UpdatedAt = time.Now()

	return c.repo.UpdatePreauthorization(ctx, preauth)
}

// GetPreauthorization retrieves a preauthorization by transaction ID
func (c *Core) GetPreauthorization(ctx context.Context, user *entity.User, transactionId int) (*entity.Preauthorization, error) {
	if user == nil {
		return nil, fmt.Errorf("user is nil")
	}

	preauth, err := c.repo.GetPreauthorizationByTransaction(ctx, transactionId)
	if err != nil {
		return nil, fmt.Errorf("failed to get preauthorization: %w", err)
	}
	if preauth == nil {
		return nil, nil
	}

	// Verify user owns this preauthorization or is admin
	if preauth.UserId != user.UserId && !user.IsPowerUser() {
		return nil, fmt.Errorf("access denied: preauthorization belongs to another user")
	}

	return preauth, nil
}

// CapturePreauthorization captures a preauthorized amount via Redsys
func (c *Core) CapturePreauthorization(ctx context.Context, user *entity.User, req *entity.CaptureOrderRequest) (*entity.CaptureOrderResponse, error) {
	if user == nil {
		return nil, fmt.Errorf("user is nil")
	}
	if req == nil {
		return nil, fmt.Errorf("request is nil")
	}
	if c.redsys == nil {
		return nil, fmt.Errorf("redsys client not configured")
	}

	// Normalize order number to 12-digit format
	orderNumber := normalizeOrderNumber(req.OriginalOrder)
	preauth, err := c.repo.GetPreauthorization(ctx, orderNumber)
	if err != nil {
		return nil, fmt.Errorf("failed to get preauthorization: %w", err)
	}
	if preauth == nil {
		return nil, fmt.Errorf("preauthorization %w", entity.ErrNotFound)
	}

	// Verify preauthorization is in correct state
	if preauth.Status != entity.PreauthorizationStatusAuthorized {
		return nil, fmt.Errorf("preauthorization is not in authorized state")
	}

	// Verify capture amount doesn't exceed preauthorized amount
	if req.Amount > preauth.PreauthorizedAmount {
		return nil, fmt.Errorf("capture amount exceeds preauthorized amount")
	}

	// Use authorization code from request if provided, otherwise from stored preauth
	authCode := req.AuthorizationCode
	if authCode == "" {
		authCode = preauth.AuthorizationCode
	}

	// Call Redsys to capture - use normalized order number
	captureReq := CaptureRequest{
		OrderNumber:       orderNumber,
		Amount:            req.Amount,
		AuthorizationCode: authCode,
	}

	resp, err := c.redsys.Capture(ctx, captureReq)
	if err != nil {
		return nil, fmt.Errorf("failed to capture: %w", err)
	}

	// Parse order number for response
	var orderNum int
	_, _ = fmt.Sscanf(req.OriginalOrder, "%d", &orderNum)

	// Default transaction type to "2" (capture) if not specified
	transactionType := req.TransactionType
	if transactionType == "" {
		transactionType = "2"
	}

	// Update preauthorization based on result
	if resp.Success {
		preauth.Status = entity.PreauthorizationStatusCaptured
		preauth.CapturedAmount = req.Amount
	} else {
		preauth.ErrorCode = resp.ErrorCode
		preauth.ErrorMessage = resp.ErrorMessage
	}
	preauth.UpdatedAt = time.Now()

	if err := c.repo.UpdatePreauthorization(ctx, preauth); err != nil {
		c.log.With(sl.Err(err)).Error("failed to update preauthorization after capture")
	}

	return &entity.CaptureOrderResponse{
		Order:           orderNum,
		Amount:          req.Amount,
		TransactionType: transactionType,
		Status:          preauth.Status,
		ErrorCode:       resp.ErrorCode,
		ErrorMessage:    resp.ErrorMessage,
	}, nil
}

// UpdatePreauthorization updates preauthorization status
func (c *Core) UpdatePreauthorization(ctx context.Context, user *entity.User, req *entity.PreauthorizationUpdateRequest) error {
	if user == nil {
		return fmt.Errorf("user is nil")
	}
	if req == nil {
		return fmt.Errorf("request is nil")
	}

	// Normalize order number to 12-digit format
	orderNumber := normalizeOrderNumber(req.OrderNumber)
	preauth, err := c.repo.GetPreauthorization(ctx, orderNumber)
	if err != nil {
		return fmt.Errorf("failed to get preauthorization: %w", err)
	}
	if preauth == nil {
		return fmt.Errorf("preauthorization %w", entity.ErrNotFound)
	}

	// Verify user owns this preauthorization or is admin
	if preauth.UserId != user.UserId && !user.IsPowerUser() {
		return fmt.Errorf("access denied: preauthorization belongs to another user")
	}

	switch req.Status {
	case "AUTHORIZED":
		preauth.Status = entity.PreauthorizationStatusAuthorized
	case "CAPTURED":
		preauth.Status = entity.PreauthorizationStatusCaptured
	case "CANCELLED":
		preauth.Status = entity.PreauthorizationStatusCancelled
	case "FAILED":
		preauth.Status = entity.PreauthorizationStatusFailed
	default:
		return fmt.Errorf("invalid status: %s", req.Status)
	}

	preauth.UpdatedAt = time.Now()
	return c.repo.UpdatePreauthorization(ctx, preauth)
}

// --- Direct Payment Methods (ported from electrum) ---

// lockOrder acquires a per-order mutex to prevent concurrent modifications.
func (c *Core) lockOrder(id int) *sync.Mutex {
	value, _ := c.paymentLocks.LoadOrStore(id, &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return mutex
}

// unlockOrder releases the per-order mutex and cleans up to prevent memory leaks.
func (c *Core) unlockOrder(id int, mutex *sync.Mutex) {
	mutex.Unlock()
	c.paymentLocks.Delete(id)
}

// payOptions changes how payTransaction charges a session.
type payOptions struct {
	// card is charged as given, without the lookup and fallback of the
	// session's own card
	card *entity.PaymentMethod
	// debt marks the order as collecting an old unpaid session
	debt bool
}

// PayTransaction initiates a direct MIT payment for a finished charging transaction.
func (c *Core) PayTransaction(ctx context.Context, transactionId int) error {
	return c.payTransaction(ctx, transactionId, payOptions{})
}

func (c *Core) payTransaction(ctx context.Context, transactionId int, opts payOptions) error {
	mutex := c.lockOrder(transactionId)
	defer c.unlockOrder(transactionId, mutex)

	log := c.log.With(slog.Int("transaction_id", transactionId))
	log.Info("pay transaction")

	if c.redsys == nil {
		return fmt.Errorf("redsys client not configured")
	}

	transaction, err := c.repo.GetTransaction(ctx, transactionId)
	if err != nil {
		log.With(sl.Err(err)).Error("failed to get transaction")
		return err
	}
	if transaction == nil {
		return fmt.Errorf("transaction %d %w", transactionId, entity.ErrNotFound)
	}
	if !transaction.IsFinished {
		return fmt.Errorf("transaction %d is not finished", transactionId)
	}

	amount := transaction.PaymentAmount - transaction.PaymentBilled
	if amount <= 0 {
		log.Warn("transaction amount is zero or already billed")
		return nil
	}

	// The Redsys request runs after this function returns, so an order opened
	// moments ago may still be waiting for its answer. Sending another one now
	// would charge the session twice: the 5-minute pass and a session start
	// can both get here for the same transaction.
	if open, e := c.repo.GetPaymentOrderByTransaction(ctx, transactionId); e == nil && open != nil &&
		time.Since(open.TimeOpened) < paymentInFlight {
		log.With(slog.Int("order", open.Order)).Info("payment already in progress")
		return nil
	}

	// Resolve user tag
	tag := transaction.UserTag
	if tag == nil {
		tag, err = c.repo.GetUserTag(ctx, transaction.IdTag)
		if err != nil {
			log.With(sl.Err(err)).Error("failed to get user tag")
			return err
		}
		// MongoDB answers a missing tag with nil, nil
		if tag == nil {
			tag = &entity.UserTag{IdTag: transaction.IdTag}
		}
	}
	if tag.UserId == "" {
		transaction.PaymentBilled = transaction.PaymentAmount
		if e := c.repo.UpdateTransactionPayment(ctx, transaction); e != nil {
			log.With(sl.Err(e)).Error("failed to update transaction")
		}
		return fmt.Errorf("empty user id for tag %s", tag.IdTag)
	}

	now := time.Now()
	paymentMethod := opts.card
	if paymentMethod == nil {
		// Resolve payment method with fallback logic
		paymentMethod = transaction.PaymentMethod
		if paymentMethod != nil {
			// The copy stored on the transaction keeps the fail count it had when
			// it was first charged; read the card's current state, or the switch
			// to another card below never sees that this one has failed since.
			if current, e := c.repo.GetPaymentMethodByIdentifier(ctx, paymentMethod.Identifier); e == nil && current != nil {
				paymentMethod = current
			}
		}
		if paymentMethod == nil {
			paymentMethod, err = c.repo.GetDefaultPaymentMethod(ctx, tag.UserId)
			if err != nil {
				// a database error says nothing about the user's cards: retry
				// later rather than write the payment off
				log.With(sl.Err(err)).Error("failed to look up payment method")
				return c.failBeforePayment(ctx, transaction, tag, "payment method lookup failed")
			}
			if paymentMethod == nil {
				// no card without failures: try the best one the user has rather
				// than not charging at all
				paymentMethod = c.pickKnownPaymentMethod(ctx, tag.UserId)
				if paymentMethod == nil {
					return c.failBeforePayment(ctx, transaction, tag, "no usable payment method")
				}
				log.With(
					sl.Secret("identifier", paymentMethod.Identifier),
					slog.Int("fail_count", paymentMethod.FailCount),
				).Warn("no card without failures; charging a previously failed card")
			}
		}
		// Try to get alternative if current has problems. Enumerate all of the user's
		// methods so that a card added between attempts (fail_count == 0) is preferred
		// over a previously-failed one, even when neither is flagged as default.
		if paymentMethod.CofTid == "" || paymentMethod.FailCount > 0 ||
			transaction.PaymentError != "" || isCardExpired(paymentMethod.ExpiryDate, now) {
			if alt := c.pickFreshPaymentMethod(ctx, tag.UserId, paymentMethod.Identifier); alt != nil {
				paymentMethod = alt
				log.With(sl.Secret("identifier", alt.Identifier)).Warn("switched to alternative payment method")
			}
		}
	}

	if isCardExpired(paymentMethod.ExpiryDate, now) {
		log.With(sl.Secret("identifier", paymentMethod.Identifier)).
			Warn("payment method expired; aborting payment")
		transaction.PaymentError = "payment method expired"
		if e := c.repo.UpdateTransactionPayment(ctx, transaction); e != nil {
			log.With(sl.Err(e)).Error("failed to update transaction on expired card")
		}
		// Drop the retry record — re-trying an expired card cannot succeed; the
		// user has to add a new one.
		if e := c.repo.DeletePaymentRetry(ctx, transactionId); e != nil {
			log.With(sl.Err(e)).Error("failed to delete payment retry for expired card")
		}
		c.payLog(ctx, entity.LogLevelError, "pay",
			"transaction %d: payment method expired (user %s); retry queue cleared",
			transactionId, tag.Username)
		return fmt.Errorf("payment method expired for transaction %d", transactionId)
	}

	// Record which card is being charged on the transaction itself.
	transaction.PaymentMethod = paymentMethod
	if e := c.repo.UpdateTransactionPayment(ctx, transaction); e != nil {
		log.With(sl.Err(e)).Error("failed to persist payment method on transaction")
	}

	// Close any previous uncompleted order for this transaction
	orderToClose, err := c.repo.GetPaymentOrderByTransaction(ctx, transactionId)
	if err == nil && orderToClose != nil {
		orderToClose.IsCompleted = true
		orderToClose.Result = "closed without response"
		orderToClose.TimeClosed = time.Now()
		if e := c.repo.SavePaymentOrder(ctx, orderToClose); e != nil {
			log.With(sl.Err(e)).Error("failed to close previous payment order")
		}
		c.updatePaymentMethodFailCounter(ctx, orderToClose.Identifier, 1)
	}

	// DisablePayment bypass for testing
	if c.disablePayment {
		transaction.PaymentBilled = transaction.PaymentAmount
		if e := c.repo.UpdateTransactionPayment(ctx, transaction); e != nil {
			log.With(sl.Err(e)).Error("failed to update transaction")
		}
		log.Info("payment disabled: transaction paid without request")
		return nil
	}

	// Create payment order
	consumed := (transaction.MeterStop - transaction.MeterStart) / 1000
	description := fmt.Sprintf("%s:%d %dkW", transaction.ChargePointId, transaction.ConnectorId, consumed)

	paymentOrder := entity.PaymentOrder{
		Amount:        amount,
		Description:   description,
		Identifier:    paymentMethod.Identifier,
		TransactionId: transactionId,
		UserId:        tag.UserId,
		UserName:      tag.Username,
		TimeOpened:    time.Now(),
		Debt:          opts.debt,
	}

	paymentOrder.Order = c.nextOrderNumber(ctx)

	if e := c.repo.SavePaymentOrder(ctx, &paymentOrder); e != nil {
		log.With(sl.Err(e)).Error("failed to save payment order")
		return e
	}

	orderNumber := fmt.Sprintf("%d", paymentOrder.Order)
	log.With(
		slog.String("order", orderNumber),
		sl.Secret("identifier", paymentMethod.Identifier),
		sl.Secret("cof_txnid", paymentMethod.CofTid),
	).Info("sending payment request")

	c.payLog(ctx, entity.LogLevelInfo, "pay",
		"transaction %d: charging %.2f on order %s (user %s, card %s)",
		transactionId, float64(amount)/100, orderNumber, tag.Username, paymentMethod.Description)

	// Process payment asynchronously
	req := PayRequest{
		OrderNumber: orderNumber,
		Amount:      amount,
		CardToken:   paymentMethod.Identifier,
		CofTid:      paymentMethod.CofTid,
	}
	c.runAsync("processPay", func(ctx context.Context) {
		c.processPay(ctx, req, paymentOrder.Order)
	})

	return nil
}

// failBeforePayment records a payment that could not be attempted: the user
// has no card that can be charged (none saved, or only expired ones or ones
// without a network transaction id), or the card lookup itself failed. It is treated like a declined payment -
// marked billed with the reason as error and put on the retry queue - so that
// a card the user adds later, or a database that recovers, gets the payment
// through, and so that the unbilled pass does not pick the transaction up
// again every five minutes.
func (c *Core) failBeforePayment(ctx context.Context, transaction *entity.Transaction, tag *entity.UserTag, reason string) error {
	transaction.PaymentBilled = transaction.PaymentAmount
	transaction.PaymentError = reason
	if e := c.repo.UpdateTransactionPayment(ctx, transaction); e != nil {
		c.log.With(slog.Int("transaction_id", transaction.TransactionId), sl.Err(e)).
			Error("failed to record payment failure")
		return e
	}
	c.schedulePaymentRetry(ctx, transaction.TransactionId, reason)

	warning := entity.PaymentWarning{
		TransactionId: transaction.TransactionId,
		ChargePointId: transaction.ChargePointId,
		CardHolder:    tag.Username,
		Amount:        transaction.PaymentAmount,
		Currency:      c.currency,
		Result:        reason,
		MaxAttempts:   maxRetryAttempts,
		OccurredAt:    time.Now(),
	}
	if retry, _ := c.repo.GetPaymentRetry(ctx, transaction.TransactionId); retry != nil {
		warning.Attempt = retry.Attempt
		c.payLog(ctx, entity.LogLevelError, "pay",
			"transaction %d: %s for user %s; next retry attempt %d at %s",
			transaction.TransactionId, reason, tag.Username, retry.Attempt,
			retry.NextRetryTime.Format(time.RFC3339))
	} else {
		warning.Exhausted = true
		c.payLog(ctx, entity.LogLevelError, "pay",
			"transaction %d: %s for user %s; retries exhausted",
			transaction.TransactionId, reason, tag.Username)
	}
	c.runAsync("dispatchPaymentWarning", func(ctx context.Context) {
		c.dispatchPaymentWarning(ctx, warning)
	})
	return fmt.Errorf("transaction %d: %s for user %s", transaction.TransactionId, reason, tag.UserId)
}

// ReturnPayment processes a full refund for a charging transaction.
func (c *Core) ReturnPayment(ctx context.Context, transactionId int) error {
	mutex := c.lockOrder(transactionId)
	defer c.unlockOrder(transactionId, mutex)

	log := c.log.With(slog.Int("transaction_id", transactionId))

	if c.redsys == nil {
		return fmt.Errorf("redsys client not configured")
	}

	transaction, err := c.repo.GetTransaction(ctx, transactionId)
	if err != nil {
		log.With(sl.Err(err)).Error("failed to get transaction for refund")
		return err
	}
	if transaction == nil {
		return fmt.Errorf("transaction %d %w", transactionId, entity.ErrNotFound)
	}
	if !transaction.IsFinished {
		return fmt.Errorf("transaction %d is not finished", transactionId)
	}

	amount := transaction.PaymentAmount
	if amount <= 0 {
		log.Warn("transaction amount is zero, nothing to refund")
		return nil
	}

	orderNumber := fmt.Sprintf("%d", transaction.PaymentOrder)

	c.payLog(ctx, entity.LogLevelInfo, "refund",
		"transaction %d: refund requested %.2f on order %s",
		transactionId, float64(amount)/100, orderNumber)

	refund := RefundRequest{
		OrderNumber: orderNumber,
		Amount:      amount,
	}
	c.runAsync("processRefund", func(ctx context.Context) {
		c.processRefund(ctx, refund, transaction.PaymentOrder)
	})

	return nil
}

// ReturnByOrder processes a refund for a specific payment order.
func (c *Core) ReturnByOrder(ctx context.Context, orderId string, amount int) error {
	if amount == 0 {
		return fmt.Errorf("amount to return is zero")
	}

	id, err := strconv.Atoi(orderId)
	if err != nil {
		return fmt.Errorf("invalid order id: %s", orderId)
	}

	mutex := c.lockOrder(id)
	defer c.unlockOrder(id, mutex)

	if c.redsys == nil {
		return fmt.Errorf("redsys client not configured")
	}

	order, err := c.repo.GetPaymentOrder(ctx, id)
	if err != nil {
		return fmt.Errorf("get payment order: %w", err)
	}
	if order == nil {
		return fmt.Errorf("payment order %d %w", id, entity.ErrNotFound)
	}
	if order.Amount < amount {
		return fmt.Errorf("order amount %d is less than return amount %d", order.Amount, amount)
	}

	c.payLog(ctx, entity.LogLevelInfo, "refund",
		"order %s: refund requested %.2f", orderId, float64(amount)/100)

	refund := RefundRequest{
		OrderNumber: orderId,
		Amount:      amount,
	}
	c.runAsync("processRefund", func(ctx context.Context) {
		c.processRefund(ctx, refund, id)
	})

	return nil
}

// Notify processes a payment notification webhook from Redsys.
func (c *Core) Notify(ctx context.Context, data []byte) error {
	params, err := url.ParseQuery(string(data))
	if err != nil {
		c.log.With(slog.String("data", string(data))).Error("failed to parse notification data")
		return fmt.Errorf("parse query: %w", err)
	}

	merchantParams := params.Get("Ds_MerchantParameters")
	if merchantParams == "" {
		return fmt.Errorf("empty merchant parameters")
	}

	paymentResult, err := c.decodePaymentParameters(merchantParams)
	if err != nil {
		return err
	}

	// The endpoint is public: nothing but the signature separates a genuine
	// Redsys callback from a forged one, and the payload below enrolls card
	// tokens and closes orders. Reject anything that does not verify.
	if c.redsys == nil {
		c.log.Error("notification rejected: redsys client not configured")
		return fmt.Errorf("redsys client not configured")
	}
	if err = c.redsys.VerifyNotification(merchantParams, params.Get("Ds_Signature"), paymentResult.Order); err != nil {
		c.log.With(
			slog.String("order", paymentResult.Order),
			sl.Err(err),
		).Error("notification signature verification failed")
		return fmt.Errorf("verify notification: %w", err)
	}

	c.runAsync("processNotifyResponse", func(ctx context.Context) {
		c.processNotifyResponse(ctx, paymentResult)
	})
	return nil
}

// processPay sends a payment request to Redsys and processes the response.
func (c *Core) processPay(ctx context.Context, req PayRequest, orderId int) {
	log := c.log.With(slog.String("order", req.OrderNumber), slog.Int("amount", req.Amount))

	resp, err := c.redsys.Pay(ctx, req)
	if err != nil {
		log.With(sl.Err(err)).Error("payment request failed")
		order, _ := c.repo.GetPaymentOrder(ctx, orderId)
		if order != nil {
			c.closeOrderOnError(ctx, order, err.Error())
		}
		return
	}

	if !resp.Success {
		log.With(slog.String("error_code", resp.ErrorCode)).Warn("payment rejected by Redsys")
		order, _ := c.repo.GetPaymentOrder(ctx, orderId)
		if order != nil {
			c.closeOrderOnError(ctx, order, resultCode(resp))
		}
		return
	}

	c.processPaymentResponse(ctx, resp, orderId)
}

// processRefund sends a refund request to Redsys and processes the response.
func (c *Core) processRefund(ctx context.Context, req RefundRequest, orderId int) {
	log := c.log.With(slog.String("order", req.OrderNumber), slog.Int("amount", req.Amount))

	resp, err := c.redsys.Refund(ctx, req)
	if err != nil {
		log.With(sl.Err(err)).Error("refund request failed")
		return
	}

	if !resp.Success {
		log.With(slog.String("error_code", resp.ErrorCode)).Warn("refund rejected by Redsys")
		order, _ := c.repo.GetPaymentOrder(ctx, orderId)
		if order != nil {
			c.closeOrderOnError(ctx, order, resultCode(resp))
		}
		return
	}

	c.processPaymentResponse(ctx, resp, orderId)
}

// processNotifyResponse handles a Redsys webhook notification.
func (c *Core) processNotifyResponse(ctx context.Context, paymentResult *entity.PaymentParameters) {
	if e := c.repo.SavePaymentResult(ctx, paymentResult); e != nil {
		c.log.With(sl.Err(e)).Error("failed to save payment result")
	}

	orderNum, err := strconv.Atoi(paymentResult.Order)
	if err != nil {
		c.log.With(sl.Err(err)).Error("failed to parse order number from notification")
		return
	}

	// Convert PaymentParameters to a CaptureResponse-like structure for processPaymentResponse
	resp := &CaptureResponse{
		Success:            paymentResult.IsApproved(),
		ResponseCode:       paymentResult.Response,
		AuthorizationCode:  paymentResult.AuthorisationCode,
		MerchantIdentifier: paymentResult.MerchantIdentifier,
		CofTxnid:           paymentResult.MerchantCofTxnid,
		CardBrand:          paymentResult.CardBrand,
		CardCountry:        paymentResult.CardCountry,
		ExpiryDate:         paymentResult.ExpiryDate,
		Order:              paymentResult.Order,
		Amount:             paymentResult.Amount,
		Currency:           paymentResult.Currency,
		TransactionType:    paymentResult.TransactionType,
		Date:               paymentResult.Date,
		Hour:               paymentResult.Hour,
	}

	if !resp.Success {
		order, _ := c.repo.GetPaymentOrder(ctx, orderNum)
		if order != nil {
			c.closeOrderOnError(ctx, order, paymentResult.Response)
		}
		return
	}

	c.processPaymentResponse(ctx, resp, orderNum)
}

// processPaymentResponse handles a successful Redsys response: updates order, transaction billing, and payment methods.
func (c *Core) processPaymentResponse(ctx context.Context, resp *CaptureResponse, orderNum int) {
	log := c.log.With(slog.String("order", fmt.Sprintf("%d", orderNum)))

	amount, _ := strconv.Atoi(resp.Amount)

	order, err := c.repo.GetPaymentOrder(ctx, orderNum)
	if err != nil {
		log.With(sl.Err(err)).Error("failed to get payment order")
		return
	}
	if order == nil {
		log.Error("payment order not found")
		return
	}

	// Close the order
	if !order.IsCompleted {
		order.Amount = amount
		order.IsCompleted = true
		order.Result = resp.ResponseCode
		order.TimeClosed = time.Now()
		order.Currency = resp.Currency
		order.Date = fmt.Sprintf("%s %s", resp.Date, resp.Hour)

		if e := c.repo.SavePaymentOrder(ctx, order); e != nil {
			log.With(sl.Err(e)).Error("failed to save payment order")
		}
	}

	// Reset fail counter on success
	c.updatePaymentMethodFailCounter(ctx, order.Identifier, 0)

	// Handle refund response (transaction type "3")
	if resp.TransactionType == "3" {
		order.RefundAmount = amount
		order.RefundTime = time.Now()
		if e := c.repo.SavePaymentOrder(ctx, order); e != nil {
			log.With(sl.Err(e)).Error("failed to save refund order")
		}
		c.payLog(ctx, entity.LogLevelInfo, "refund",
			"order %d: refunded %.2f (user %s)",
			order.Order, float64(amount)/100, order.UserName)
		return
	}

	// Update transaction billing
	if order.TransactionId > 0 {
		transaction, e := c.repo.GetTransaction(ctx, order.TransactionId)
		if e != nil {
			log.With(sl.Err(e)).Error("failed to get transaction")
			return
		}
		if transaction == nil {
			log.Error("transaction not found for order")
			return
		}

		transaction.PaymentOrder = order.Order
		transaction.PaymentBilled = transaction.PaymentBilled + order.Amount
		transaction.PaymentError = ""
		transaction.AddOrder(*order)

		if e := c.repo.UpdateTransactionPayment(ctx, transaction); e != nil {
			log.With(sl.Err(e)).Error("failed to update transaction billing")
		}

		if e := c.repo.DeletePaymentRetry(ctx, order.TransactionId); e != nil {
			log.With(sl.Err(e)).Error("failed to delete payment retry record")
		}

		// the session is paid: queue its invoice (never fails the payment)
		c.enqueueInvoice(ctx, transaction, order.UserId)

		c.payLog(ctx, entity.LogLevelInfo, "pay",
			"transaction %d: payment captured %.2f on order %d (user %s)",
			order.TransactionId, float64(order.Amount)/100, order.Order, order.UserName)

		c.collectDebtsAsync(order.UserId, order.Identifier)
	} else {
		// No transaction linked — this is a card enrollment response; save payment method
		pm := entity.PaymentMethod{
			Description: "**** **** **** ****",
			Identifier:  resp.MerchantIdentifier,
			CofTid:      resp.CofTxnid,
			CardBrand:   resp.CardBrand,
			CardCountry: resp.CardCountry,
			ExpiryDate:  resp.ExpiryDate,
			UserId:      order.UserId,
			UserName:    order.UserName,
		}
		if pm.Identifier != "" && pm.UserId != "" {
			if c.hasPaymentMethod(ctx, pm.UserId, pm.Identifier) {
				// the user enrolled a card already on file: take the fresh COF data
				// so a card shut out by failed payments can be charged again
				if e := c.repo.RenewPaymentMethod(ctx, &pm); e != nil {
					log.With(sl.Err(e)).Error("failed to renew payment method from response")
					c.payLog(ctx, entity.LogLevelError, "method",
						"enrollment: failed to renew card for user %s: %v", pm.UserName, e)
				} else {
					log.With(sl.Secret("identifier", pm.Identifier)).Info("payment method renewed")
					c.payLog(ctx, entity.LogLevelInfo, "method",
						"enrollment: card renewed for user %s (expiry %s)", pm.UserName, pm.ExpiryDate)
					c.collectDebtsAsync(pm.UserId, pm.Identifier)
				}
			} else if e := c.repo.SavePaymentMethod(ctx, &pm); e != nil {
				log.With(sl.Err(e)).Error("failed to save payment method from response")
				c.payLog(ctx, entity.LogLevelError, "method",
					"enrollment: failed to save card for user %s: %v", pm.UserName, e)
			} else {
				log.With(sl.Secret("identifier", pm.Identifier)).Info("payment method saved")
				c.payLog(ctx, entity.LogLevelInfo, "method",
					"enrollment: card saved for user %s (expiry %s)", pm.UserName, pm.ExpiryDate)
				c.collectDebtsAsync(pm.UserId, pm.Identifier)
			}
		}

		// Refund the enrollment charge
		if order.Amount > 0 {
			id := fmt.Sprintf("%d", order.Order)
			if e := c.ReturnByOrder(ctx, id, order.Amount); e != nil {
				log.With(sl.Err(e)).Error("failed to refund enrollment charge")
			}
		}
	}
}

// resultCode produces a non-empty, traceable result string for a failed
// Redsys response. Gateway-level rejections (SISxxxx error codes, non-200
// responses, empty merchant parameters) carry no Ds_Response code, so the
// diagnostic lives in ErrorCode / ErrorMessage instead.
func resultCode(resp *CaptureResponse) string {
	switch {
	case resp.ResponseCode != "":
		return resp.ResponseCode
	case resp.ErrorCode != "":
		return resp.ErrorCode
	case resp.ErrorMessage != "":
		return resp.ErrorMessage
	default:
		return "unknown error"
	}
}

// closeOrderOnError marks a payment order as failed and updates the related transaction.
func (c *Core) closeOrderOnError(ctx context.Context, order *entity.PaymentOrder, result string) {
	if result == "" {
		result = "unknown error"
	}

	// A declined old debt says little about a card that has just been
	// charged or enrolled; counting it would bar the card from new sessions.
	if !order.Debt {
		c.updatePaymentMethodFailCounter(ctx, order.Identifier, 1)
	}

	if !order.IsCompleted {
		order.IsCompleted = true
		order.Result = result
		order.TimeClosed = time.Now()
		if e := c.repo.SavePaymentOrder(ctx, order); e != nil {
			c.log.With(sl.Err(e)).Error("failed to save payment order on error")
		}
	}

	warning := entity.PaymentWarning{
		TransactionId: order.TransactionId,
		OrderNumber:   order.Order,
		CardHolder:    order.UserName,
		Amount:        order.Amount,
		Currency:      order.Currency,
		Result:        result,
		MaxAttempts:   maxRetryAttempts,
		OccurredAt:    time.Now(),
	}

	if order.TransactionId > 0 {
		c.log.With(slog.Int("transaction_id", order.TransactionId)).Info("closing transaction on payment error")
		transaction, e := c.repo.GetTransaction(ctx, order.TransactionId)
		if e != nil {
			c.log.With(sl.Err(e)).Error("failed to get transaction")
		} else if transaction == nil {
			c.log.With(slog.Int("transaction_id", order.TransactionId)).Warn("transaction not found on payment error")
		} else {
			transaction.PaymentBilled = transaction.PaymentAmount
			transaction.PaymentOrder = order.Order
			transaction.PaymentError = result
			transaction.AddOrder(*order)
			if e := c.repo.UpdateTransactionPayment(ctx, transaction); e != nil {
				c.log.With(sl.Err(e)).Error("failed to update transaction on error")
			}

			// A debt whose retries were exhausted stays so: it is collected
			// again on the user's next successful payment, not on a schedule.
			queued, _ := c.repo.GetPaymentRetry(ctx, order.TransactionId)
			if !order.Debt || queued != nil {
				c.schedulePaymentRetry(ctx, order.TransactionId, result)
			}

			warning.ChargePointId = transaction.ChargePointId
			if order.Debt && queued == nil {
				warning.Exhausted = true
				c.payLog(ctx, entity.LogLevelError, "debt",
					"transaction %d: unpaid session not collected on order %d (%s); next try after the user's next successful payment",
					order.TransactionId, order.Order, result)
			} else if retry, _ := c.repo.GetPaymentRetry(ctx, order.TransactionId); retry != nil {
				warning.Attempt = retry.Attempt
				c.payLog(ctx, entity.LogLevelError, "pay",
					"transaction %d: payment failed on order %d (%s); next retry attempt %d at %s",
					order.TransactionId, order.Order, result, retry.Attempt,
					retry.NextRetryTime.Format(time.RFC3339))
			} else {
				warning.Exhausted = true
				c.payLog(ctx, entity.LogLevelError, "pay",
					"transaction %d: payment failed on order %d (%s); retries exhausted",
					order.TransactionId, order.Order, result)
			}
		}
	}

	c.runAsync("dispatchPaymentWarning", func(ctx context.Context) {
		c.dispatchPaymentWarning(ctx, warning)
	})
}

// dispatchPaymentWarning emails a payment-failure alert to every user who
// opted in to warning emails. It runs in its own goroutine so email I/O never
// blocks order/transaction persistence.
func (c *Core) dispatchPaymentWarning(ctx context.Context, w entity.PaymentWarning) {
	if c.mail == nil {
		return
	}

	recipients, err := c.repo.GetWarningEmailRecipients(ctx)
	if err != nil {
		c.log.With(sl.Err(err)).Error("failed to load warning email recipients")
		return
	}

	for _, u := range recipients {
		if u.WarningEmail == "" {
			continue
		}
		if e := c.mail.SendPaymentWarning(ctx, u.WarningEmail, w); e != nil {
			c.log.With(
				sl.Err(e),
				slog.String("to", u.WarningEmail),
				slog.Int("transaction_id", w.TransactionId),
			).Error("failed to send payment warning email")
			continue
		}
		c.log.With(
			slog.String("to", u.WarningEmail),
			slog.Int("transaction_id", w.TransactionId),
		).Info("payment warning email sent")
	}
}

// validateStartTransactionPaymentMethod ensures the user has a usable payment
// method (fail_count == 0) before a remote start is dispatched. If the request
// names a specific PaymentMethodId, that method must belong to the user and be
// usable; otherwise at least one usable method must exist. A session billed on
// a free plan needs no card, but what the user still owes is settled first.
func (c *Core) validateStartTransactionPaymentMethod(ctx context.Context, request *entity.UserRequest) error {
	tag, err := c.repo.GetUserTag(ctx, request.Token)
	if err != nil {
		return fmt.Errorf("resolve user tag: %w", err)
	}
	if tag.UserId == "" {
		return fmt.Errorf("user tag %s has no user id", tag.IdTag)
	}

	if err = c.settleOutstanding(ctx, tag); err != nil {
		return err
	}

	if c.startsFree(ctx, tag.Username, time.Now()) {
		return nil
	}

	methods, err := c.repo.GetPaymentMethods(ctx, tag.UserId)
	if err != nil {
		return fmt.Errorf("load payment methods: %w", err)
	}

	now := time.Now()
	if request.PaymentMethodId != "" {
		for _, pm := range methods {
			if pm.Identifier != request.PaymentMethodId {
				continue
			}
			if pm.FailCount > 0 {
				return refuse(ErrCardFailed, "selected payment method has failed previous transactions; choose a different card")
			}
			if isCardExpiringSoon(pm.ExpiryDate, now) {
				return refuse(ErrCardExpiring, "selected payment method expires within one month; add a new card")
			}
			return nil
		}
		return refuse(ErrCardNotFound, "selected payment method not found for user")
	}

	for _, pm := range methods {
		if pm.FailCount <= 0 && !isCardExpiringSoon(pm.ExpiryDate, now) {
			return nil
		}
	}
	return refuse(ErrNoPaymentMethod, "no usable payment method; add a new card or contact support")
}

// startsFree reports whether a session started at now would be billed on a
// plan that costs nothing, so no card is needed (P-251). It picks the plan as
// evsys does when the session starts (billing choosePaymentPlan): the user's
// own active plan while its time window is open, the default plan otherwise.
// The window is read in the plan time zone (time_zone, Europe/Madrid on prod).
// Any failure to read a plan counts as paid.
func (c *Core) startsFree(ctx context.Context, username string, now time.Time) bool {
	if username == "" {
		return false
	}
	now = now.In(c.planLocation)
	plan, err := c.repo.GetUserPaymentPlan(ctx, username)
	if err != nil {
		c.log.Warn("read user payment plan", slog.String("user", username), sl.Err(err))
		return false
	}
	if plan == nil || !plan.IsCurrentTimeRange(now) {
		if plan, err = c.repo.GetDefaultPaymentPlan(ctx); err != nil {
			c.log.Warn("read default payment plan", sl.Err(err))
			return false
		}
	}
	return plan != nil && plan.IsFree()
}

// settleOutstanding charges what the user still owes before a new session
// starts, and refuses the start when that fails. Sessions are charged after
// they end, on the next pass of the payment processor; without this, a user
// could start a second session in that gap on a card that is about to be
// declined (transactions 5091 and 5092). Owing means a finished session not
// charged yet, or a failed payment that is still in the retry queue; failures
// whose retries are exhausted do not block.
func (c *Core) settleOutstanding(ctx context.Context, tag *entity.UserTag) error {
	if c.redsys == nil || c.disablePayment {
		return nil
	}
	transactions, err := c.repo.GetUserOutstandingTransactions(ctx, tag.UserId)
	if err != nil {
		return fmt.Errorf("check unpaid sessions: %w", err)
	}
	for _, t := range transactions {
		if err = c.settleTransaction(ctx, tag, t); err != nil {
			return err
		}
	}
	return nil
}

func (c *Core) settleTransaction(ctx context.Context, tag *entity.UserTag, t *entity.Transaction) error {
	id := t.TransactionId
	if t.PaymentBilled < t.PaymentAmount {
		c.payLog(ctx, entity.LogLevelInfo, "pay",
			"transaction %d: charging now, user %s is starting a new session", id, tag.Username)
		if err := c.guardPayment(ctx, id, func() error { return c.PayTransaction(ctx, id) }); err != nil {
			return refuse(ErrUnpaidSession, "previous session %d could not be paid: %v; update your payment method", id, err)
		}
	} else {
		retry, _ := c.repo.GetPaymentRetry(ctx, id)
		if retry == nil {
			return nil
		}
		// Charging the card that just failed again would most likely fail
		// again; only a card added since is worth trying now.
		if c.pickFreshPaymentMethod(ctx, tag.UserId, "") == nil {
			return refuse(ErrUnpaidSession, "previous session %d is unpaid (%s); add a new payment method", id, t.PaymentError)
		}
		c.payLog(ctx, entity.LogLevelInfo, "retry",
			"transaction %d: charging now, user %s is starting a new session", id, tag.Username)
		if err := c.guardPayment(ctx, id, func() error { return c.retryOne(ctx, id, retry.Attempt) }); err != nil {
			return refuse(ErrUnpaidSession, "previous session %d could not be paid: %v; update your payment method", id, err)
		}
	}
	return c.awaitPayment(ctx, id)
}

// collectDebtsAsync starts collectDebts in the background.
func (c *Core) collectDebtsAsync(userId, identifier string) {
	if c.redsys == nil || c.disablePayment || userId == "" || identifier == "" {
		return
	}
	c.runAsync("collectDebts", func(ctx context.Context) {
		c.collectDebts(ctx, userId, identifier)
	})
}

// collectDebts charges one of the user's failed payments to a card that has
// just proved it works: a payment was captured on it, or the user saved or
// enrolled it again. Failures whose retries are exhausted are otherwise never
// charged again (transaction 3709: declined in February, the user paid every
// session since on a new card); queued ones need not wait for their slot.
// One payment at a time, oldest first: its capture comes back here through
// processPaymentResponse and collects the next, a decline ends the run. The
// decline neither counts against the card nor revives exhausted retries
// (closeOrderOnError), and a payment tried within debtRetryGap is left for
// later, so a card that declines an old debt is not asked on every session.
func (c *Core) collectDebts(ctx context.Context, userId, identifier string) {
	log := c.log.With(slog.String("subsystem", "debts"), sl.Secret("user_id", userId))

	now := time.Now()
	methods, err := c.repo.GetPaymentMethods(ctx, userId)
	if err != nil {
		log.With(sl.Err(err)).Error("failed to look up payment methods")
		return
	}
	var card *entity.PaymentMethod
	for _, pm := range methods {
		if pm != nil && pm.Identifier == identifier {
			card = pm
			break
		}
	}
	if card == nil || card.CofTid == "" || card.FailCount > 0 || isCardExpired(card.ExpiryDate, now) {
		return
	}

	transactions, err := c.repo.GetUserOutstandingTransactions(ctx, userId)
	if err != nil {
		log.With(sl.Err(err)).Error("failed to look up unpaid sessions")
		return
	}
	for _, t := range transactions {
		// not charged yet: the unbilled pass sends it within minutes
		if t.PaymentBilled < t.PaymentAmount || t.PaymentError == "" {
			continue
		}
		if triedSince(t, now.Add(-debtRetryGap)) {
			continue
		}
		id := t.TransactionId
		if open, e := c.repo.GetPaymentOrderByTransaction(ctx, id); e == nil && open != nil &&
			time.Since(open.TimeOpened) < paymentInFlight {
			continue
		}
		reopened, err := c.repo.ReopenFailedPayment(ctx, id, t.PaymentError)
		if err != nil {
			log.With(slog.Int("transaction_id", id), sl.Err(err)).Error("failed to reopen unpaid session")
			return
		}
		if !reopened {
			// paid or picked up by another path since the lookup
			continue
		}

		c.payLog(ctx, entity.LogLevelInfo, "debt",
			"transaction %d: collecting unpaid %.2f (%s) from user %s",
			id, float64(t.PaymentAmount)/100, t.PaymentError, card.UserName)
		opts := payOptions{card: card, debt: true}
		if err = c.guardPayment(ctx, id, func() error { return c.payTransaction(ctx, id, opts) }); err != nil {
			log.With(slog.Int("transaction_id", id), sl.Err(err)).Warn("failed to collect unpaid session")
		}
		return
	}
}

// triedSince reports whether a payment order for the session was opened after
// the given time.
func triedSince(t *entity.Transaction, since time.Time) bool {
	for _, o := range t.PaymentOrders {
		if o.TimeOpened.After(since) {
			return true
		}
	}
	return false
}

// awaitPayment waits for the answer to a payment just sent: the Redsys request
// runs asynchronously and records its result on the transaction.
func (c *Core) awaitPayment(ctx context.Context, transactionId int) error {
	ctx, cancel := context.WithTimeout(ctx, settleTimeout)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		t, err := c.repo.GetTransaction(ctx, transactionId)
		if err == nil && t != nil && t.PaymentBilled >= t.PaymentAmount {
			if t.PaymentError != "" {
				return refuse(ErrUnpaidSession, "payment for previous session %d failed (%s); update your payment method", transactionId, t.PaymentError)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return refuse(ErrPaymentPending, "payment for previous session %d is still being processed; try again in a minute", transactionId)
		case <-ticker.C:
		}
	}
}

// updatePaymentMethodFailCounter updates the fail count for a payment method.
// count=0 resets, count>0 increments.
func (c *Core) updatePaymentMethodFailCounter(ctx context.Context, identifier string, count int) {
	if identifier == "" {
		return
	}

	pm, err := c.repo.GetPaymentMethodByIdentifier(ctx, identifier)
	if err != nil || pm == nil {
		return
	}

	newCount := count
	if count > 0 {
		newCount = pm.FailCount + 1
	}

	if e := c.repo.UpdatePaymentMethodFailCount(ctx, identifier, newCount); e != nil {
		c.log.With(sl.Err(e)).Error("failed to update payment method fail counter")
	}
}

// decodePaymentParameters decodes base64-encoded Redsys merchant parameters.
func (c *Core) decodePaymentParameters(encodedParams string) (*entity.PaymentParameters, error) {
	decoded, err := base64.StdEncoding.DecodeString(encodedParams)
	if err != nil {
		return nil, fmt.Errorf("decode parameters: %w", err)
	}
	var result entity.PaymentParameters
	if err := json.Unmarshal(decoded, &result); err != nil {
		return nil, fmt.Errorf("parse parameters: %w", err)
	}
	return &result, nil
}

// StartPaymentProcessor launches a background goroutine that periodically checks for
// unbilled transactions and processes payment retries.
func (c *Core) StartPaymentProcessor() {
	c.stopPaymentProcessor = make(chan struct{})
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				c.processUnbilledTransactions(ctx)
				c.processPaymentRetries(ctx)
				c.processInvoices(ctx)
				cancel()
			case <-c.stopPaymentProcessor:
				return
			}
		}
	}()
	c.log.Info("payment processor started")
}

// StopPaymentProcessor signals the payment processor goroutine to stop.
func (c *Core) StopPaymentProcessor() {
	if c.stopPaymentProcessor != nil {
		close(c.stopPaymentProcessor)
		c.log.Info("payment processor stopped")
	}
}

// processUnbilledTransactions finds all unbilled transactions and initiates payment for each.
func (c *Core) processUnbilledTransactions(ctx context.Context) {
	if c.redsys == nil {
		return
	}

	transactions, err := c.repo.GetUnbilledTransactions(ctx)
	if err != nil {
		c.log.With(sl.Err(err)).Error("failed to get unbilled transactions")
		return
	}

	for _, tx := range transactions {
		// Skip transactions that already have a retry record (handled by processPaymentRetries)
		retry, _ := c.repo.GetPaymentRetry(ctx, tx.TransactionId)
		if retry != nil {
			continue
		}

		c.log.With(slog.Int("transaction_id", tx.TransactionId)).Info("processing unbilled transaction")
		if e := c.guardPayment(ctx, tx.TransactionId, func() error { return c.PayTransaction(ctx, tx.TransactionId) }); e != nil {
			c.log.With(
				slog.Int("transaction_id", tx.TransactionId),
				sl.Err(e),
			).Warn("failed to process unbilled transaction")
		}
	}
}

// processPaymentRetries finds pending retry records and re-attempts payment.
func (c *Core) processPaymentRetries(ctx context.Context) {
	if c.redsys == nil {
		return
	}

	retries, err := c.repo.GetPendingRetries(ctx, time.Now())
	if err != nil {
		c.log.With(sl.Err(err)).Error("failed to get pending retries")
		return
	}

	for _, retry := range retries {
		_ = c.guardPayment(ctx, retry.TransactionId, func() error { return c.retryOne(ctx, retry.TransactionId, retry.Attempt) })
	}
}

// guardPayment runs one transaction's payment step and turns a panic into an
// error. The processor runs on a bare goroutine: unrecovered, a panic on one
// transaction kills the whole backend, and as the same transaction comes up
// again on the next pass after the restart, it keeps killing it.
func (c *Core) guardPayment(ctx context.Context, transactionId int, step func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			c.log.With(
				slog.Int("transaction_id", transactionId),
				slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())),
			).Error("payment processing panicked")
			c.payLog(ctx, entity.LogLevelError, "pay", "transaction %d: internal error while processing payment", transactionId)
			err = fmt.Errorf("transaction %d: panic: %v", transactionId, r)
		}
	}()
	return step()
}

// pickFreshPaymentMethod returns a usable payment method (CofTid set,
// fail_count == 0, not expired) other than skipIdentifier. Prefers the user's
// default; otherwise returns the first usable method found. Returns nil when none.
func (c *Core) pickFreshPaymentMethod(ctx context.Context, userId, skipIdentifier string) *entity.PaymentMethod {
	methods, err := c.repo.GetPaymentMethods(ctx, userId)
	if err != nil || len(methods) == 0 {
		return nil
	}
	now := time.Now()
	var fallback *entity.PaymentMethod
	for _, pm := range methods {
		if pm == nil || pm.Identifier == skipIdentifier {
			continue
		}
		if pm.FailCount > 0 || pm.CofTid == "" {
			continue
		}
		if isCardExpired(pm.ExpiryDate, now) {
			continue
		}
		if pm.IsDefault {
			return pm
		}
		if fallback == nil {
			fallback = pm
		}
	}
	return fallback
}

// hasPaymentMethod reports whether the user already has the card on file.
func (c *Core) hasPaymentMethod(ctx context.Context, userId, identifier string) bool {
	methods, err := c.repo.GetPaymentMethods(ctx, userId)
	if err != nil {
		return false
	}
	for _, pm := range methods {
		if pm != nil && pm.Identifier == identifier {
			return true
		}
	}
	return false
}

// pickKnownPaymentMethod returns the user's card most likely to work when none
// is free of failures: one that can be charged at all (CofTid set, not
// expired), with the fewest failures, the default winning a tie. Returns nil
// when the user has no such card.
func (c *Core) pickKnownPaymentMethod(ctx context.Context, userId string) *entity.PaymentMethod {
	methods, err := c.repo.GetPaymentMethods(ctx, userId)
	if err != nil {
		return nil
	}
	now := time.Now()
	var best *entity.PaymentMethod
	for _, pm := range methods {
		if pm == nil || pm.CofTid == "" || isCardExpired(pm.ExpiryDate, now) {
			continue
		}
		if best == nil || pm.FailCount < best.FailCount ||
			(pm.FailCount == best.FailCount && pm.IsDefault && !best.IsDefault) {
			best = pm
		}
	}
	return best
}

// payLog persists an entry into the payment activity log so admins can trace
// every payment-related action (charges, retries, refunds, card changes) from
// the Payment log page in the frontend. Failures are swallowed and logged via
// slog — the log is observational and must not block the main payment flow.
func (c *Core) payLog(ctx context.Context, level, category, format string, args ...any) {
	if c.repo == nil {
		return
	}
	text := fmt.Sprintf(format, args...)
	now := time.Now().UTC()
	msg := &entity.LogMessage{
		Time:      now.Format("02-01-2006 15:04:05"),
		Level:     level,
		Category:  category,
		Text:      text,
		Timestamp: now,
	}
	if err := c.repo.WritePaymentLog(ctx, msg); err != nil {
		c.log.With(sl.Err(err)).Warn("failed to write payment log entry")
	}
}

// parseCardExpiry parses a Redsys YYMM expiry string into the last instant of
// the expiry month. ok=false when the value is empty or malformed.
func parseCardExpiry(expiry string) (time.Time, bool) {
	if len(expiry) != 4 {
		return time.Time{}, false
	}
	yy, err := strconv.Atoi(expiry[:2])
	if err != nil {
		return time.Time{}, false
	}
	mm, err := strconv.Atoi(expiry[2:])
	if err != nil || mm < 1 || mm > 12 {
		return time.Time{}, false
	}
	return time.Date(2000+yy, time.Month(mm)+1, 1, 0, 0, 0, 0, time.UTC).Add(-time.Nanosecond), true
}

// isCardExpired reports whether the card's expiry month has already passed.
// Cards with unparseable expiry are treated as not expired (legacy data).
func isCardExpired(expiry string, now time.Time) bool {
	end, ok := parseCardExpiry(expiry)
	if !ok {
		return false
	}
	return now.After(end)
}

// isCardExpiringSoon reports whether the card has less than one month left
// before its expiry. Used at session start to refuse cards that won't survive
// a typical charging+billing cycle.
func isCardExpiringSoon(expiry string, now time.Time) bool {
	end, ok := parseCardExpiry(expiry)
	if !ok {
		return false
	}
	return end.Sub(now) < 30*24*time.Hour
}

// retryOne resets a transaction's payment state and re-invokes PayTransaction.
// Shared by the background scheduler and the manual force-retry endpoint.
func (c *Core) retryOne(ctx context.Context, transactionId int, attempt int) error {
	log := c.log.With(
		slog.Int("transaction_id", transactionId),
		slog.Int("attempt", attempt),
	)

	transaction, err := c.repo.GetTransaction(ctx, transactionId)
	if err != nil {
		log.With(sl.Err(err)).Error("failed to get transaction for retry")
		return err
	}
	if transaction == nil {
		log.Warn("transaction not found for retry, removing retry record")
		_ = c.repo.DeletePaymentRetry(ctx, transactionId)
		return fmt.Errorf("transaction %d %w", transactionId, entity.ErrNotFound)
	}

	transaction.PaymentBilled = 0
	transaction.PaymentError = ""
	if e := c.repo.UpdateTransactionPayment(ctx, transaction); e != nil {
		log.With(sl.Err(e)).Error("failed to reset transaction for retry")
		return e
	}

	log.Info("retrying payment")
	c.payLog(ctx, entity.LogLevelInfo, "retry",
		"transaction %d: retry attempt %d starting", transactionId, attempt)
	if e := c.PayTransaction(ctx, transactionId); e != nil {
		log.With(sl.Err(e)).Warn("payment retry failed")
		return e
	}
	return nil
}

// ForcePaymentRetry triggers an immediate retry of the payment for the given
// transaction, bypassing the scheduled next_retry_time. Power user only.
func (c *Core) ForcePaymentRetry(ctx context.Context, author *entity.User, transactionId int) error {
	if err := c.requirePowerUser(author); err != nil {
		return err
	}
	if c.redsys == nil {
		return fmt.Errorf("payment provider not configured")
	}

	// A retry record may not exist — e.g., when attempts were exhausted and the
	// record was deleted, or the failure path bypassed scheduling (expired card).
	// Allow force-retry in those cases too; retryOne handles a missing record.
	attempt := 0
	if retry, err := c.repo.GetPaymentRetry(ctx, transactionId); err == nil && retry != nil {
		attempt = retry.Attempt
	}

	c.log.With(
		slog.String("user", author.Username),
		slog.Int("transaction_id", transactionId),
		slog.Int("attempt", attempt),
	).Info("force payment retry requested")

	c.payLog(ctx, entity.LogLevelInfo, "retry",
		"transaction %d: force retry requested by %s (last attempt %d)",
		transactionId, author.Username, attempt)

	return c.retryOne(ctx, transactionId, attempt)
}

// schedulePaymentRetry creates or updates a retry record for a failed payment.
func (c *Core) schedulePaymentRetry(ctx context.Context, transactionId int, lastError string) {
	log := c.log.With(slog.Int("transaction_id", transactionId))

	existing, _ := c.repo.GetPaymentRetry(ctx, transactionId)

	var attempt int
	if existing != nil {
		attempt = existing.Attempt + 1
	} else {
		attempt = 1
	}

	if attempt > maxRetryAttempts {
		log.With(slog.Int("attempts", attempt-1)).Warn("payment retries exhausted")
		_ = c.repo.DeletePaymentRetry(ctx, transactionId)
		return
	}

	now := time.Now()
	retry := &entity.PaymentRetry{
		TransactionId: transactionId,
		Attempt:       attempt,
		NextRetryTime: now.Add(retryDelays[attempt-1]),
		LastError:     lastError,
		UpdatedAt:     now,
	}
	if existing == nil {
		retry.CreatedAt = now
	} else {
		retry.CreatedAt = existing.CreatedAt
	}

	if e := c.repo.SavePaymentRetry(ctx, retry); e != nil {
		log.With(sl.Err(e)).Error("failed to save payment retry")
		return
	}

	log.With(
		slog.Int("attempt", attempt),
		slog.Time("next_retry", retry.NextRetryTime),
	).Info("payment retry scheduled")
}

// ListWebhookSubscribers returns all webhook subscribers (admin only).
func (c *Core) ListWebhookSubscribers(ctx context.Context, author *entity.User) ([]*entity.WebhookSubscriber, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	return c.repo.ListWebhookSubscribers(ctx)
}

// SaveWebhookSubscriber creates or updates a webhook subscriber (admin only).
func (c *Core) SaveWebhookSubscriber(ctx context.Context, author *entity.User, sub *entity.WebhookSubscriber) (*entity.WebhookSubscriber, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	return c.repo.SaveWebhookSubscriber(ctx, sub)
}

// DeleteWebhookSubscriber removes a webhook subscriber (admin only).
func (c *Core) DeleteWebhookSubscriber(ctx context.Context, author *entity.User, id string) error {
	if err := c.requirePowerUser(author); err != nil {
		return err
	}
	return c.repo.DeleteWebhookSubscriber(ctx, id)
}

// GetWebhookHealth returns per-subscriber delivery counters joined with the
// subscriber configuration (admin only). Subscribers without outbox documents get
// zero counters; outbox rows whose subscriber config was deleted are still listed,
// marked as not configured.
func (c *Core) GetWebhookHealth(ctx context.Context, author *entity.User) ([]*entity.WebhookHealthView, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	subscribers, err := c.repo.ListWebhookSubscribers(ctx)
	if err != nil {
		return nil, err
	}
	stats, err := c.repo.GetWebhookOutboxStats(ctx)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]*entity.WebhookOutboxStats, len(stats))
	for _, s := range stats {
		byName[s.Subscriber] = s
	}
	views := make([]*entity.WebhookHealthView, 0, len(subscribers)+len(stats))
	for _, sub := range subscribers {
		view := &entity.WebhookHealthView{
			Name:       sub.Name,
			URL:        sub.URL,
			IsEnabled:  sub.IsEnabled,
			Configured: true,
		}
		if s, ok := byName[sub.Name]; ok {
			view.Pending = s.Pending
			view.Delivered = s.Delivered
			view.Failed = s.Failed
			view.OldestPending = s.OldestPending
			view.LastDelivered = s.LastDelivered
			delete(byName, sub.Name)
		}
		views = append(views, view)
	}
	for _, s := range byName {
		views = append(views, &entity.WebhookHealthView{
			Name:          s.Subscriber,
			Pending:       s.Pending,
			Delivered:     s.Delivered,
			Failed:        s.Failed,
			OldestPending: s.OldestPending,
			LastDelivered: s.LastDelivered,
		})
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Name < views[j].Name })
	return views, nil
}

// ListWebhookFailures returns recent failed or retrying deliveries (admin only).
func (c *Core) ListWebhookFailures(ctx context.Context, author *entity.User) ([]*entity.WebhookDeliveryView, error) {
	if err := c.requirePowerUser(author); err != nil {
		return nil, err
	}
	return c.repo.ListWebhookProblemDeliveries(ctx, 100)
}

func (c *Core) SiteConcurrencyReport(ctx context.Context, user *entity.User, from, to time.Time, locationId string, minSessions, maxSegments int) ([]*entity.SiteConcurrency, error) {
	err := c.checkSubsystemAccess(user, subSystemReports)
	if err != nil {
		return nil, err
	}
	return c.reports.SiteConcurrency(ctx, from, to, locationId, minSessions, maxSegments)
}
