package core

import (
	"context"
	"evsys-back/entity"
	"time"
)

type Repository interface {
	GetConfig(ctx context.Context, name string) (any, error)
	ReadLog(ctx context.Context, name string, filter *entity.LogFilter) (any, error)

	GetUserInfo(ctx context.Context, accessLevel int, username string) (*entity.UserInfo, error)
	GetWarningEmailRecipients(ctx context.Context) ([]*entity.User, error)

	GetLocations(ctx context.Context) ([]*entity.Location, error)
	GetAllLocations(ctx context.Context) ([]*entity.Location, error)
	GetChargePoints(ctx context.Context, level int, searchTerm string) ([]*entity.ChargePoint, error)
	GetChargePoint(ctx context.Context, level int, id string) (*entity.ChargePoint, error)
	LocationChargePointIds(ctx context.Context, locationId string) ([]string, error)
	UpdateChargePoint(ctx context.Context, level int, chargePoint *entity.ChargePoint) error
	ChargePointExists(ctx context.Context, id string) (bool, error)
	GetStationPasswordTime(ctx context.Context, id string) (*time.Time, error)
	SaveChargePointCredentials(ctx context.Context, credentials *entity.ChargePointCredentials) error

	GetActiveTransactions(ctx context.Context, userId string) ([]*entity.ChargeState, error)
	GetTransactions(ctx context.Context, userId string, period string) ([]*entity.Transaction, error)
	GetFilteredTransactions(ctx context.Context, filter *entity.TransactionFilter) ([]*entity.Transaction, error)
	GetTransactionState(ctx context.Context, userId string, level int, id int) (*entity.ChargeState, error)
	GetRecentUserChargePoints(ctx context.Context, userId string) ([]*entity.ChargePoint, error)
	GetAllActiveTransactions(ctx context.Context, level int) ([]*entity.ChargeState, error)
	ErrorSummary(ctx context.Context, from, to time.Time, chargePointId string) ([]*entity.ErrorSummary, error)

	GetPaymentMethods(ctx context.Context, userId string) ([]*entity.PaymentMethod, error)
	SavePaymentMethod(ctx context.Context, paymentMethod *entity.PaymentMethod) error
	UpdatePaymentMethod(ctx context.Context, paymentMethod *entity.PaymentMethod) error
	DeletePaymentMethod(ctx context.Context, paymentMethod *entity.PaymentMethod) error
	GetInvoiceProfile(ctx context.Context, userId string) (*entity.InvoiceProfile, error)
	SaveInvoiceProfile(ctx context.Context, profile *entity.InvoiceProfile) error
	DeleteInvoiceProfile(ctx context.Context, userId string) error
	SetInvoiceProfileContact(ctx context.Context, userId, contactId string) error

	// Invoice queue: one job per transaction
	CreateInvoiceJob(ctx context.Context, job *entity.InvoiceJob) (bool, error)
	UpdateInvoiceJob(ctx context.Context, job *entity.InvoiceJob) error
	GetPendingInvoiceJobs(ctx context.Context, now time.Time) ([]*entity.InvoiceJob, error)
	ListInvoiceJobs(ctx context.Context, statuses ...string) ([]*entity.InvoiceJob, error)
	GetInvoiceJob(ctx context.Context, transactionId int) (*entity.InvoiceJob, error)
	GetLastOrder(ctx context.Context) (*entity.PaymentOrder, error)
	SavePaymentOrder(ctx context.Context, order *entity.PaymentOrder) error
	// AddPaymentOrder stores a new order; false if its number is taken.
	AddPaymentOrder(ctx context.Context, order *entity.PaymentOrder) (bool, error)
	GetPaymentOrderByTransaction(ctx context.Context, transactionId int) (*entity.PaymentOrder, error)

	// Direct payment methods
	GetTransaction(ctx context.Context, id int) (*entity.Transaction, error)
	UpdateTransactionPayment(ctx context.Context, transaction *entity.Transaction) error
	GetUserTag(ctx context.Context, idTag string) (*entity.UserTag, error)
	GetUserPaymentPlan(ctx context.Context, username string) (*entity.PaymentPlan, error)
	GetDefaultPaymentPlan(ctx context.Context) (*entity.PaymentPlan, error)
	GetUserTags(ctx context.Context, userId string) ([]entity.UserTag, error)
	GetDefaultPaymentMethod(ctx context.Context, userId string) (*entity.PaymentMethod, error)
	GetPaymentMethodByIdentifier(ctx context.Context, identifier string) (*entity.PaymentMethod, error)
	UpdatePaymentMethodFailCount(ctx context.Context, identifier string, count int) error
	RenewPaymentMethod(ctx context.Context, paymentMethod *entity.PaymentMethod) error
	GetPaymentOrder(ctx context.Context, id int) (*entity.PaymentOrder, error)
	SavePaymentResult(ctx context.Context, paymentParameters *entity.PaymentParameters) error

	// Payment processing methods
	GetUnbilledTransactions(ctx context.Context) ([]*entity.Transaction, error)
	GetUserOutstandingTransactions(ctx context.Context, userId string) ([]*entity.Transaction, error)
	ReopenFailedPayment(ctx context.Context, transactionId int, paymentError string) (bool, error)

	// Payment retry methods
	SavePaymentRetry(ctx context.Context, retry *entity.PaymentRetry) error
	GetPaymentRetry(ctx context.Context, transactionId int) (*entity.PaymentRetry, error)
	GetPendingRetries(ctx context.Context, now time.Time) ([]*entity.PaymentRetry, error)
	GetAllPaymentRetries(ctx context.Context) ([]*entity.PaymentRetry, error)
	DeletePaymentRetry(ctx context.Context, transactionId int) error

	// Preauthorization methods
	SavePreauthorization(ctx context.Context, preauth *entity.Preauthorization) error
	GetPreauthorization(ctx context.Context, orderNumber string) (*entity.Preauthorization, error)
	GetPreauthorizationByTransaction(ctx context.Context, transactionId int) (*entity.Preauthorization, error)
	UpdatePreauthorization(ctx context.Context, preauth *entity.Preauthorization) error
	GetLastPreauthorizationOrder(ctx context.Context) (*entity.Preauthorization, error)

	// Payment activity log
	WritePaymentLog(ctx context.Context, msg *entity.LogMessage) error

	// Mail subscriptions
	ListMailSubscriptions(ctx context.Context) ([]*entity.MailSubscription, error)
	ListMailSubscriptionsByPeriod(ctx context.Context, period string) ([]*entity.MailSubscription, error)
	GetMailSubscription(ctx context.Context, id string) (*entity.MailSubscription, error)
	SaveMailSubscription(ctx context.Context, sub *entity.MailSubscription) (*entity.MailSubscription, error)
	DeleteMailSubscription(ctx context.Context, id string) error

	// Webhook subscribers and delivery health (collections written by evsys)
	ListWebhookSubscribers(ctx context.Context) ([]*entity.WebhookSubscriber, error)
	SaveWebhookSubscriber(ctx context.Context, sub *entity.WebhookSubscriber) (*entity.WebhookSubscriber, error)
	DeleteWebhookSubscriber(ctx context.Context, id string) error
	GetWebhookOutboxStats(ctx context.Context) ([]*entity.WebhookOutboxStats, error)
	ListWebhookProblemDeliveries(ctx context.Context, limit int) ([]*entity.WebhookDeliveryView, error)
}
