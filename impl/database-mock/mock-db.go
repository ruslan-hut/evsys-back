package database_mock

import (
	"context"
	"evsys-back/entity"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"
)

// MockDB provides an in-memory database implementation for testing
type MockDB struct {
	// seq makes generated ids unique: the clock alone repeats on systems
	// whose time resolution is coarser than a nanosecond
	seq                int
	users              map[string]*entity.User                  // key: username
	usersById          map[string]*entity.User                  // key: userId
	tokens             map[string]*entity.User                  // key: token
	userTags           map[string][]entity.UserTag              // key: userId
	allTags            map[string]bool                          // key: idTag (for uniqueness check)
	invites            map[string]*entity.Invite                // key: code
	transactions       map[int]*entity.Transaction              // key: transactionId
	chargeStates       map[int]*entity.ChargeState              // key: transactionId
	meterValues        map[int][]entity.TransactionMeter        // key: transactionId
	paymentMethods     map[string][]*entity.PaymentMethod       // key: userId
	paymentPlans       map[string]*entity.PaymentPlan           // key: planId
	invoiceProfiles    map[string]*entity.InvoiceProfile        // key: userId
	paymentOrders      map[int]*entity.PaymentOrder             // key: orderId
	ordersByTx         map[int]*entity.PaymentOrder             // key: transactionId
	preauthorizations  map[string]*entity.Preauthorization      // key: orderNumber
	preauthByTx        map[int]*entity.Preauthorization         // key: transactionId
	paymentRetries     map[int]*entity.PaymentRetry             // key: transactionId
	invoiceJobs        map[int]*entity.InvoiceJob               // key: transactionId
	mailSubscriptions  map[string]*entity.MailSubscription      // key: id
	webhookSubscribers map[string]*entity.WebhookSubscriber     // key: id
	oauthClients       map[string]*entity.OAuthClient           // key: clientId
	oauthTokens        map[string]*entity.OAuthToken            // key: hash
	chargePoints       map[string]*entity.ChargePoint           // key: chargePointId, see SeedChargePoint
	credentials        map[string]entity.ChargePointCredentials // key: chargePointId
	aiSettings         *entity.AIReportSettings
	aiReports          map[string]*entity.AIReport // key: id
	aiUsage            []*entity.AIUsage
	lastOrderId        int
	mux                sync.RWMutex
}

// NewMockDB creates a new MockDB with initialized maps
func NewMockDB() *MockDB {
	db := &MockDB{}
	db.clear()
	return db
}

// clear (re)initializes all data maps. It does not touch the mutex.
func (db *MockDB) clear() {
	db.users = make(map[string]*entity.User)
	db.usersById = make(map[string]*entity.User)
	db.tokens = make(map[string]*entity.User)
	db.userTags = make(map[string][]entity.UserTag)
	db.allTags = make(map[string]bool)
	db.invites = make(map[string]*entity.Invite)
	db.transactions = make(map[int]*entity.Transaction)
	db.chargeStates = make(map[int]*entity.ChargeState)
	db.meterValues = make(map[int][]entity.TransactionMeter)
	db.paymentMethods = make(map[string][]*entity.PaymentMethod)
	db.paymentPlans = make(map[string]*entity.PaymentPlan)
	db.invoiceProfiles = make(map[string]*entity.InvoiceProfile)
	db.paymentOrders = make(map[int]*entity.PaymentOrder)
	db.ordersByTx = make(map[int]*entity.PaymentOrder)
	db.preauthorizations = make(map[string]*entity.Preauthorization)
	db.preauthByTx = make(map[int]*entity.Preauthorization)
	db.paymentRetries = make(map[int]*entity.PaymentRetry)
	db.invoiceJobs = make(map[int]*entity.InvoiceJob)
	db.mailSubscriptions = make(map[string]*entity.MailSubscription)
	db.webhookSubscribers = make(map[string]*entity.WebhookSubscriber)
	db.chargePoints = make(map[string]*entity.ChargePoint)
	db.credentials = make(map[string]entity.ChargePointCredentials)
	db.oauthClients = make(map[string]*entity.OAuthClient)
	db.oauthTokens = make(map[string]*entity.OAuthToken)
	db.aiSettings = nil
	db.aiReports = make(map[string]*entity.AIReport)
	db.aiUsage = nil
	db.lastOrderId = 0
}

// Reset clears all data from the mock database
func (db *MockDB) Reset() {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.clear()
}

// SeedUser adds a test user to the mock database
func (db *MockDB) SeedUser(user *entity.User) {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.users[user.Username] = user
	if user.UserId != "" {
		db.usersById[user.UserId] = user
	}
	if user.Token != "" {
		db.tokens[user.Token] = user
	}
}

// SeedPaymentPlan adds a payment plan to the mock database
func (db *MockDB) SeedPaymentPlan(plan *entity.PaymentPlan) {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.paymentPlans[plan.PlanId] = plan
}

// SeedInvite adds a test invite code to the mock database
func (db *MockDB) SeedInvite(code string) {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.invites[code] = &entity.Invite{Code: code}
}

// SeedTransaction adds a test transaction to the mock database
func (db *MockDB) SeedTransaction(tx *entity.Transaction) {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.transactions[tx.TransactionId] = tx
}

// SeedChargeState adds a test charge state to the mock database
func (db *MockDB) SeedChargeState(state *entity.ChargeState) {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.chargeStates[state.TransactionId] = state
}

// SeedPaymentOrder adds a test payment order to the mock database
func (db *MockDB) SeedPaymentOrder(order *entity.PaymentOrder) {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.paymentOrders[order.Order] = order
	if order.TransactionId > 0 {
		db.ordersByTx[order.TransactionId] = order
	}
	if order.Order > db.lastOrderId {
		db.lastOrderId = order.Order
	}
}

// SetLastOrder makes GetLastOrder answer with an order that is not the last
// one, as MongoDB does when time_opened of an order is wrong.
func (db *MockDB) SetLastOrder(number int) {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.paymentOrders[number] = &entity.PaymentOrder{Order: number, IsCompleted: true}
	db.lastOrderId = number
}

// --- User Methods ---

func (db *MockDB) GetUser(_ context.Context, username string) (*entity.User, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	user, ok := db.users[username]
	if !ok {
		return nil, fmt.Errorf("user %w", entity.ErrNotFound)
	}
	found := *user
	return &found, nil
}

func (db *MockDB) GetUserPaymentPlan(_ context.Context, username string) (*entity.PaymentPlan, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	user, ok := db.users[username]
	if !ok || user.PaymentPlan == "" {
		return nil, nil
	}
	plan, ok := db.paymentPlans[user.PaymentPlan]
	if !ok || !plan.IsActive {
		return nil, nil
	}
	return plan, nil
}

func (db *MockDB) GetUserById(_ context.Context, userId string) (*entity.User, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	user, ok := db.usersById[userId]
	if !ok {
		return nil, nil
	}
	return user, nil
}

func (db *MockDB) GetUsers(_ context.Context) ([]*entity.User, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	users := make([]*entity.User, 0, len(db.users))
	for _, user := range db.users {
		users = append(users, user)
	}
	return users, nil
}

func (db *MockDB) GetUserInfo(_ context.Context, level int, userId string) (*entity.UserInfo, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	user, ok := db.usersById[userId]
	if !ok {
		user, ok = db.users[userId]
	}
	if !ok {
		return nil, nil
	}
	return &entity.UserInfo{
		Username: user.Username,
		Name:     user.Name,
		Role:     user.Role,
	}, nil
}

func (db *MockDB) AddUser(_ context.Context, user *entity.User) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	// a copy, as in MongoDB: the caller clears the password in its own object
	stored := *user
	db.users[user.Username] = &stored
	if user.UserId != "" {
		db.usersById[user.UserId] = &stored
	}
	if user.Token != "" {
		db.tokens[user.Token] = &stored
	}
	return nil
}

func (db *MockDB) UpdateUser(_ context.Context, user *entity.User) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	existing, ok := db.users[user.Username]
	if !ok {
		return fmt.Errorf("user %w", entity.ErrNotFound)
	}
	// Update existing user fields
	existing.Name = user.Name
	existing.Email = user.Email
	existing.Role = user.Role
	existing.AccessLevel = user.AccessLevel
	existing.PaymentPlan = user.PaymentPlan
	existing.Password = user.Password
	existing.WarningEmailsEnabled = user.WarningEmailsEnabled
	existing.WarningEmail = user.WarningEmail
	return nil
}

func (db *MockDB) GetWarningEmailRecipients(_ context.Context) ([]*entity.User, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	var users []*entity.User
	for _, u := range db.users {
		if u.WarningEmailsEnabled {
			users = append(users, u)
		}
	}
	return users, nil
}

func (db *MockDB) DeleteUser(_ context.Context, username string) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	user, ok := db.users[username]
	if !ok {
		return fmt.Errorf("user %w", entity.ErrNotFound)
	}
	// Remove from all maps
	delete(db.users, username)
	if user.UserId != "" {
		delete(db.usersById, user.UserId)
	}
	if user.Token != "" {
		delete(db.tokens, user.Token)
	}
	return nil
}

func (db *MockDB) UpdateLastSeen(_ context.Context, user *entity.User) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	if existing, ok := db.users[user.Username]; ok {
		existing.LastSeen = user.LastSeen
		existing.Token = user.Token
	}
	return nil
}

func (db *MockDB) CheckUsername(_ context.Context, username string) error {
	db.mux.RLock()
	defer db.mux.RUnlock()
	if _, ok := db.users[username]; ok {
		return fmt.Errorf("username exists")
	}
	return nil
}

func (db *MockDB) CheckToken(_ context.Context, token string) (*entity.User, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	user, ok := db.tokens[token]
	if !ok {
		return nil, nil
	}
	found := *user
	return &found, nil
}

// --- User Tags ---

func (db *MockDB) GetUserTags(_ context.Context, userId string) ([]entity.UserTag, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	tags, ok := db.userTags[userId]
	if !ok {
		return nil, nil
	}
	return tags, nil
}

func (db *MockDB) AddUserTag(_ context.Context, userTag *entity.UserTag) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.userTags[userTag.UserId] = append(db.userTags[userTag.UserId], *userTag)
	db.allTags[userTag.IdTag] = true
	return nil
}

func (db *MockDB) CheckUserTag(_ context.Context, idTag string) error {
	db.mux.RLock()
	defer db.mux.RUnlock()
	if _, ok := db.allTags[idTag]; ok {
		return fmt.Errorf("tag exists")
	}
	return nil
}

func (db *MockDB) UpdateTagLastSeen(_ context.Context, userTag *entity.UserTag) error {
	return nil
}

func (db *MockDB) GetAllUserTags(_ context.Context) ([]*entity.UserTag, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	result := make([]*entity.UserTag, 0)
	for _, tags := range db.userTags {
		for i := range tags {
			result = append(result, &tags[i])
		}
	}
	return result, nil
}

func (db *MockDB) GetUserTagByIdTag(_ context.Context, idTag string) (*entity.UserTag, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	for _, tags := range db.userTags {
		for i := range tags {
			if tags[i].IdTag == idTag {
				return &tags[i], nil
			}
		}
	}
	return nil, fmt.Errorf("tag %w", entity.ErrNotFound)
}

func (db *MockDB) UpdateUserTag(_ context.Context, userTag *entity.UserTag) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	for userId, tags := range db.userTags {
		for i := range tags {
			if tags[i].IdTag == userTag.IdTag {
				// If user changed, move tag to new user
				if tags[i].UserId != userTag.UserId {
					// Remove from old user
					db.userTags[userId] = append(tags[:i], tags[i+1:]...)
					// Add to new user
					db.userTags[userTag.UserId] = append(db.userTags[userTag.UserId], *userTag)
				} else {
					// Update in place
					tags[i] = *userTag
				}
				return nil
			}
		}
	}
	return fmt.Errorf("tag %w", entity.ErrNotFound)
}

func (db *MockDB) DeleteUserTag(_ context.Context, idTag string) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	for userId, tags := range db.userTags {
		for i := range tags {
			if tags[i].IdTag == idTag {
				db.userTags[userId] = append(tags[:i], tags[i+1:]...)
				delete(db.allTags, idTag)
				return nil
			}
		}
	}
	return fmt.Errorf("tag %w", entity.ErrNotFound)
}

// --- Invite Codes ---

func (db *MockDB) AddInviteCode(_ context.Context, invite *entity.Invite) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.invites[invite.Code] = invite
	return nil
}

func (db *MockDB) CheckInviteCode(_ context.Context, code string) (bool, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	_, ok := db.invites[code]
	return ok, nil
}

func (db *MockDB) DeleteInviteCode(_ context.Context, code string) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	delete(db.invites, code)
	return nil
}

// --- Transactions ---

func (db *MockDB) GetTransaction(_ context.Context, id int) (*entity.Transaction, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	tx, ok := db.transactions[id]
	if !ok {
		return nil, nil
	}
	// a copy, as MongoDB decodes a fresh document on every read: callers
	// mutate what they get and write it back with UpdateTransactionPayment
	cp := *tx
	return &cp, nil
}

func (db *MockDB) GetTransactionByTag(_ context.Context, idTag string, timeStart time.Time) (*entity.Transaction, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	for _, tx := range db.transactions {
		if tx.IdTag == idTag && tx.TimeStart.After(timeStart) {
			return tx, nil
		}
	}
	return nil, nil
}

func (db *MockDB) GetTransactionState(_ context.Context, userId string, level int, id int) (*entity.ChargeState, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	state, ok := db.chargeStates[id]
	if !ok {
		return nil, nil
	}
	return state, nil
}

func (db *MockDB) GetActiveTransactions(_ context.Context, userId string) ([]*entity.ChargeState, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()

	// Get user's tags
	tags, ok := db.userTags[userId]
	if !ok || len(tags) == 0 {
		return nil, nil
	}

	// Collect idTags
	idTagSet := make(map[string]bool)
	for _, tag := range tags {
		idTagSet[tag.IdTag] = true
	}

	// Find active transactions (not finished) that match user's tags
	states := make([]*entity.ChargeState, 0)
	for txId, tx := range db.transactions {
		if idTagSet[tx.IdTag] && !tx.IsFinished {
			if state, exists := db.chargeStates[txId]; exists {
				states = append(states, state)
			}
		}
	}
	return states, nil
}

func (db *MockDB) GetTransactions(_ context.Context, userId string, period string) ([]*entity.Transaction, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()

	// Get user's tags
	tags, ok := db.userTags[userId]
	if !ok || len(tags) == 0 {
		return nil, nil
	}

	// Collect idTags
	idTagSet := make(map[string]bool)
	for _, tag := range tags {
		idTagSet[tag.IdTag] = true
	}

	// Find transactions that match user's tags
	txs := make([]*entity.Transaction, 0)
	for _, tx := range db.transactions {
		if idTagSet[tx.IdTag] {
			txs = append(txs, tx)
		}
	}
	return txs, nil
}

func (db *MockDB) GetFilteredTransactions(_ context.Context, filter *entity.TransactionFilter) ([]*entity.Transaction, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()

	// Build set of id_tags to filter by username
	var usernameIdTags map[string]bool
	if filter.Username != "" {
		usernameIdTags = make(map[string]bool)
		for _, tags := range db.userTags {
			for _, tag := range tags {
				if tag.Username == filter.Username {
					usernameIdTags[tag.IdTag] = true
				}
			}
		}
		if len(usernameIdTags) == 0 {
			return []*entity.Transaction{}, nil
		}
	}

	txs := make([]*entity.Transaction, 0)
	for _, tx := range db.transactions {
		// Only finished transactions
		if !tx.IsFinished {
			continue
		}

		// Filter by username (via id_tags)
		if usernameIdTags != nil && !usernameIdTags[tx.IdTag] {
			continue
		}

		// Filter by id_tag
		if filter.IdTag != "" && tx.IdTag != filter.IdTag {
			continue
		}

		// Filter by charge_point_id
		if filter.ChargePointIds != nil {
			if !slices.Contains(filter.ChargePointIds, tx.ChargePointId) {
				continue
			}
		} else if filter.ChargePointId != "" && tx.ChargePointId != filter.ChargePointId {
			continue
		}

		// Filter by date range
		if filter.From != nil && tx.TimeStart.Before(*filter.From) {
			continue
		}
		if filter.To != nil && tx.TimeStart.After(*filter.To) {
			continue
		}

		txs = append(txs, tx)
	}

	sort.Slice(txs, func(i, j int) bool { return txs[i].TimeStart.After(txs[j].TimeStart) })
	if filter.Limit > 0 && int64(len(txs)) > filter.Limit {
		txs = txs[:filter.Limit]
	}
	return txs, nil
}

func (db *MockDB) GetAllActiveTransactions(_ context.Context, _ int) ([]*entity.ChargeState, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	states := make([]*entity.ChargeState, 0)
	for txId, tx := range db.transactions {
		if tx.IsFinished {
			continue
		}
		if state, exists := db.chargeStates[txId]; exists {
			states = append(states, state)
		}
	}
	return states, nil
}

func (db *MockDB) GetTransactionsToBill(userId string) ([]*entity.Transaction, error) {
	return nil, nil
}

func (db *MockDB) UpdateTransactionPayment(_ context.Context, transaction *entity.Transaction) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.transactions[transaction.TransactionId] = transaction
	return nil
}

// --- Meter Values ---

func (db *MockDB) GetLastMeterValue(_ context.Context, transactionId int) (*entity.TransactionMeter, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	values, ok := db.meterValues[transactionId]
	if !ok || len(values) == 0 {
		return nil, nil
	}
	return &values[len(values)-1], nil
}

func (db *MockDB) GetMeterValues(_ context.Context, transactionId int, from time.Time) ([]entity.TransactionMeter, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	values, ok := db.meterValues[transactionId]
	if !ok {
		return nil, nil
	}
	result := make([]entity.TransactionMeter, 0)
	for _, v := range values {
		if v.Time.After(from) {
			result = append(result, v)
		}
	}
	return result, nil
}

// --- Payment Methods ---

func (db *MockDB) GetPaymentMethods(_ context.Context, userId string) ([]*entity.PaymentMethod, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	methods, ok := db.paymentMethods[userId]
	if !ok {
		return nil, nil
	}
	return methods, nil
}

func (db *MockDB) SavePaymentMethod(_ context.Context, paymentMethod *entity.PaymentMethod) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.paymentMethods[paymentMethod.UserId] = append(db.paymentMethods[paymentMethod.UserId], paymentMethod)
	return nil
}

func (db *MockDB) UpdatePaymentMethod(_ context.Context, paymentMethod *entity.PaymentMethod) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	methods := db.paymentMethods[paymentMethod.UserId]
	for i, m := range methods {
		if m.Identifier == paymentMethod.Identifier {
			methods[i] = paymentMethod
			break
		}
	}
	return nil
}

func (db *MockDB) DeletePaymentMethod(_ context.Context, paymentMethod *entity.PaymentMethod) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	methods := db.paymentMethods[paymentMethod.UserId]
	for i, m := range methods {
		if m.Identifier == paymentMethod.Identifier {
			db.paymentMethods[paymentMethod.UserId] = append(methods[:i], methods[i+1:]...)
			break
		}
	}
	return nil
}

// --- Invoice profiles ---

func (db *MockDB) GetInvoiceProfile(_ context.Context, userId string) (*entity.InvoiceProfile, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	p, ok := db.invoiceProfiles[userId]
	if !ok {
		return nil, nil
	}
	cp := *p
	return &cp, nil
}

func (db *MockDB) SaveInvoiceProfile(_ context.Context, profile *entity.InvoiceProfile) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	cp := *profile
	if old, ok := db.invoiceProfiles[profile.UserId]; ok {
		cp.HoldedContactId = old.HoldedContactId
		cp.CreatedAt = old.CreatedAt
	} else {
		cp.CreatedAt = profile.UpdatedAt
	}
	db.invoiceProfiles[profile.UserId] = &cp
	return nil
}

func (db *MockDB) DeleteInvoiceProfile(_ context.Context, userId string) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	if _, ok := db.invoiceProfiles[userId]; !ok {
		return fmt.Errorf("invoice profile %w", entity.ErrNotFound)
	}
	delete(db.invoiceProfiles, userId)
	return nil
}

func (db *MockDB) SetInvoiceProfileContact(_ context.Context, userId, contactId string) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	p, ok := db.invoiceProfiles[userId]
	if !ok {
		return fmt.Errorf("invoice profile %w", entity.ErrNotFound)
	}
	p.HoldedContactId = contactId
	return nil
}

// --- Invoice jobs ---

func (db *MockDB) CreateInvoiceJob(_ context.Context, job *entity.InvoiceJob) (bool, error) {
	db.mux.Lock()
	defer db.mux.Unlock()
	if _, ok := db.invoiceJobs[job.TransactionId]; ok {
		return false, nil
	}
	cp := *job
	db.invoiceJobs[job.TransactionId] = &cp
	return true, nil
}

func (db *MockDB) UpdateInvoiceJob(_ context.Context, job *entity.InvoiceJob) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	if _, ok := db.invoiceJobs[job.TransactionId]; !ok {
		return fmt.Errorf("invoice job %w", entity.ErrNotFound)
	}
	cp := *job
	db.invoiceJobs[job.TransactionId] = &cp
	return nil
}

func (db *MockDB) GetPendingInvoiceJobs(_ context.Context, now time.Time) ([]*entity.InvoiceJob, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	var result []*entity.InvoiceJob
	for _, job := range db.invoiceJobs {
		if job.Status == entity.InvoiceJobPending && !job.NextAttemptTime.After(now) {
			cp := *job
			result = append(result, &cp)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].TransactionId < result[j].TransactionId })
	return result, nil
}

func (db *MockDB) ListInvoiceJobs(_ context.Context, statuses ...string) ([]*entity.InvoiceJob, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	var result []*entity.InvoiceJob
	for _, job := range db.invoiceJobs {
		if len(statuses) == 0 || slices.Contains(statuses, job.Status) {
			cp := *job
			result = append(result, &cp)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].TransactionId < result[j].TransactionId })
	return result, nil
}

// GetInvoiceJob returns the transaction's job, nil if there is none.
func (db *MockDB) GetInvoiceJob(_ context.Context, transactionId int) (*entity.InvoiceJob, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	job, ok := db.invoiceJobs[transactionId]
	if !ok {
		return nil, nil
	}
	cp := *job
	return &cp, nil
}

// --- Payment Orders ---

func (db *MockDB) GetLastOrder(_ context.Context) (*entity.PaymentOrder, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	if db.lastOrderId == 0 {
		return nil, nil
	}
	return db.paymentOrders[db.lastOrderId], nil
}

func (db *MockDB) SavePaymentOrder(_ context.Context, order *entity.PaymentOrder) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.storeOrder(order)
	return nil
}

func (db *MockDB) AddPaymentOrder(_ context.Context, order *entity.PaymentOrder) (bool, error) {
	db.mux.Lock()
	defer db.mux.Unlock()
	if _, taken := db.paymentOrders[order.Order]; taken {
		return false, nil
	}
	db.storeOrder(order)
	return true, nil
}

// storeOrder keeps a copy, as MongoDB does; the caller holds the lock.
func (db *MockDB) storeOrder(order *entity.PaymentOrder) {
	stored := *order
	db.paymentOrders[order.Order] = &stored
	if order.TransactionId > 0 {
		db.ordersByTx[order.TransactionId] = &stored
	}
	if order.Order > db.lastOrderId {
		db.lastOrderId = order.Order
	}
}

func (db *MockDB) GetPaymentOrder(_ context.Context, id int) (*entity.PaymentOrder, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	order, ok := db.paymentOrders[id]
	if !ok {
		return nil, nil
	}
	found := *order
	return &found, nil
}

func (db *MockDB) GetPaymentOrderByTransaction(_ context.Context, transactionId int) (*entity.PaymentOrder, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	// as MongoDB: only an order still open
	order, ok := db.ordersByTx[transactionId]
	if !ok || order.IsCompleted {
		return nil, nil
	}
	found := *order
	return &found, nil
}

func (db *MockDB) SavePaymentResult(_ context.Context, paymentParameters *entity.PaymentParameters) error {
	return nil
}

func (db *MockDB) WritePaymentLog(_ context.Context, _ *entity.LogMessage) error {
	return nil
}

func (db *MockDB) GetUserTag(_ context.Context, idTag string) (*entity.UserTag, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	for _, tags := range db.userTags {
		for i := range tags {
			if tags[i].IdTag == idTag {
				return &tags[i], nil
			}
		}
	}
	return nil, fmt.Errorf("tag %w", entity.ErrNotFound)
}

func (db *MockDB) GetDefaultPaymentMethod(_ context.Context, userId string) (*entity.PaymentMethod, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	// as MongoDB: the usable default, else any usable method, else nil, nil
	var fallback *entity.PaymentMethod
	for _, m := range db.paymentMethods[userId] {
		if m.FailCount > 0 {
			continue
		}
		if m.IsDefault {
			return m, nil
		}
		if fallback == nil {
			fallback = m
		}
	}
	return fallback, nil
}

func (db *MockDB) GetPaymentMethodByIdentifier(_ context.Context, identifier string) (*entity.PaymentMethod, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	for _, methods := range db.paymentMethods {
		for _, m := range methods {
			if m.Identifier == identifier {
				return m, nil
			}
		}
	}
	return nil, fmt.Errorf("payment method %w", entity.ErrNotFound)
}

func (db *MockDB) UpdatePaymentMethodFailCount(_ context.Context, identifier string, count int) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	for _, methods := range db.paymentMethods {
		for _, m := range methods {
			if m.Identifier == identifier {
				m.FailCount = count
				return nil
			}
		}
	}
	return nil
}

func (db *MockDB) RenewPaymentMethod(_ context.Context, paymentMethod *entity.PaymentMethod) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	for _, m := range db.paymentMethods[paymentMethod.UserId] {
		if m.Identifier == paymentMethod.Identifier {
			m.CofTid = paymentMethod.CofTid
			m.CardBrand = paymentMethod.CardBrand
			m.CardCountry = paymentMethod.CardCountry
			m.ExpiryDate = paymentMethod.ExpiryDate
			m.FailCount = 0
			return nil
		}
	}
	return fmt.Errorf("payment method %w", entity.ErrNotFound)
}

func (db *MockDB) GetPaymentParameters(orderId string) (*entity.PaymentParameters, error) {
	return nil, nil
}

// --- Locations and Charge Points ---

func (db *MockDB) ReadLog(_ context.Context, logName string, _ *entity.LogFilter) (any, error) {
	return nil, nil
}

func (db *MockDB) ReadLogAfter(_ context.Context, timeStart time.Time) ([]*entity.FeatureMessage, error) {
	return nil, nil
}

func (db *MockDB) GetConfig(_ context.Context, name string) (any, error) {
	return nil, nil
}

func (db *MockDB) GetAllLocations(_ context.Context) ([]*entity.Location, error) {
	return nil, nil
}

func (db *MockDB) GetLocations(_ context.Context) ([]*entity.Location, error) {
	return nil, nil
}

func (db *MockDB) GetChargePoints(_ context.Context, level int, searchTerm string) ([]*entity.ChargePoint, error) {
	return nil, nil
}

func (db *MockDB) LocationChargePointIds(_ context.Context, _ string) ([]string, error) {
	return []string{}, nil
}

func (db *MockDB) GetChargePoint(_ context.Context, level int, id string) (*entity.ChargePoint, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	cp, ok := db.chargePoints[id]
	if !ok || cp.AccessLevel > level {
		return nil, nil
	}
	found := *cp
	return &found, nil
}

func (db *MockDB) UpdateChargePoint(_ context.Context, level int, chargePoint *entity.ChargePoint) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	cp, ok := db.chargePoints[chargePoint.Id]
	if !ok || cp.AccessLevel > level {
		return fmt.Errorf("no charge point found")
	}
	saved := *chargePoint
	db.chargePoints[chargePoint.Id] = &saved
	return nil
}

func (db *MockDB) GetRecentUserChargePoints(_ context.Context, userId string) ([]*entity.ChargePoint, error) {
	return nil, nil
}

// --- Reports ---

func (db *MockDB) TotalsByMonth(_ context.Context, from, to time.Time, userGroup string, _ []string) ([]any, error) {
	return nil, nil
}

func (db *MockDB) TotalsByUsers(_ context.Context, from, to time.Time, userGroup string, _ []string) ([]any, error) {
	return nil, nil
}

func (db *MockDB) TotalsByCharger(_ context.Context, from, to time.Time, userGroup string, _ []string) ([]any, error) {
	return nil, nil
}

func (db *MockDB) TotalsByHour(_ context.Context, from, to time.Time, userGroup string, _ []string) ([]any, error) {
	return nil, nil
}

func (db *MockDB) PowerStats(_ context.Context, from, to time.Time, _ []string, userGroup, groupBy string) ([]*entity.PowerStats, error) {
	return nil, nil
}

func (db *MockDB) StationUptime(_ context.Context, from, to time.Time, _ []string) ([]*entity.StationUptime, error) {
	return nil, nil
}

func (db *MockDB) StationStatus(_ context.Context, _ []string) ([]*entity.StationStatus, error) {
	return nil, nil
}

func (db *MockDB) SiteConcurrency(_ context.Context, from, to time.Time, locationId string, minSessions, maxSegments int) ([]*entity.SiteConcurrency, error) {
	return nil, nil
}

func (db *MockDB) DashboardTotals(_ context.Context, _, _ time.Time, _ string) (*entity.DashboardTotals, error) {
	return &entity.DashboardTotals{}, nil
}

func (db *MockDB) LocationLoad(_ context.Context, _, _ time.Time, _ string, _ int) ([]entity.LoadPoint, error) {
	return nil, nil
}

// --- Preauthorizations ---

func (db *MockDB) SavePreauthorization(_ context.Context, preauth *entity.Preauthorization) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.preauthorizations[preauth.OrderNumber] = preauth
	if preauth.TransactionId > 0 {
		db.preauthByTx[preauth.TransactionId] = preauth
	}
	return nil
}

func (db *MockDB) GetPreauthorization(_ context.Context, orderNumber string) (*entity.Preauthorization, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	preauth, ok := db.preauthorizations[orderNumber]
	if !ok {
		return nil, nil
	}
	return preauth, nil
}

func (db *MockDB) GetPreauthorizationByTransaction(_ context.Context, transactionId int) (*entity.Preauthorization, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	preauth, ok := db.preauthByTx[transactionId]
	if !ok {
		return nil, nil
	}
	return preauth, nil
}

func (db *MockDB) UpdatePreauthorization(_ context.Context, preauth *entity.Preauthorization) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	existing, ok := db.preauthorizations[preauth.OrderNumber]
	if !ok {
		return fmt.Errorf("preauthorization %w", entity.ErrNotFound)
	}
	existing.AuthorizationCode = preauth.AuthorizationCode
	existing.CapturedAmount = preauth.CapturedAmount
	existing.Status = preauth.Status
	existing.ErrorCode = preauth.ErrorCode
	existing.ErrorMessage = preauth.ErrorMessage
	existing.MerchantData = preauth.MerchantData
	existing.UpdatedAt = preauth.UpdatedAt
	return nil
}

func (db *MockDB) GetLastPreauthorizationOrder(_ context.Context) (*entity.Preauthorization, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	var latest *entity.Preauthorization
	for _, preauth := range db.preauthorizations {
		if latest == nil || preauth.CreatedAt.After(latest.CreatedAt) {
			latest = preauth
		}
	}
	return latest, nil
}

// --- Payment Retries ---

func (db *MockDB) GetUnbilledTransactions(_ context.Context) ([]*entity.Transaction, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	var result []*entity.Transaction
	for _, tx := range db.transactions {
		if tx.IsFinished && tx.PaymentAmount > 0 && tx.PaymentBilled < tx.PaymentAmount {
			result = append(result, tx)
		}
	}
	return result, nil
}

func (db *MockDB) GetUserOutstandingTransactions(_ context.Context, userId string) ([]*entity.Transaction, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	idTags := map[string]bool{}
	for _, tag := range db.userTags[userId] {
		idTags[tag.IdTag] = true
	}
	var result []*entity.Transaction
	for _, tx := range db.transactions {
		if !idTags[tx.IdTag] || !tx.IsFinished || tx.PaymentAmount <= 0 {
			continue
		}
		if tx.PaymentBilled < tx.PaymentAmount || tx.PaymentError != "" {
			result = append(result, tx)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].TimeStop.Before(result[j].TimeStop) })
	return result, nil
}

func (db *MockDB) ReopenFailedPayment(_ context.Context, transactionId int, paymentError string) (bool, error) {
	db.mux.Lock()
	defer db.mux.Unlock()
	tx, ok := db.transactions[transactionId]
	if !ok || paymentError == "" || tx.PaymentError != paymentError || tx.PaymentBilled < tx.PaymentAmount {
		return false, nil
	}
	cp := *tx
	cp.PaymentBilled = 0
	cp.PaymentError = ""
	db.transactions[transactionId] = &cp
	return true, nil
}

func (db *MockDB) SavePaymentRetry(_ context.Context, retry *entity.PaymentRetry) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.paymentRetries[retry.TransactionId] = retry
	return nil
}

func (db *MockDB) GetPaymentRetry(_ context.Context, transactionId int) (*entity.PaymentRetry, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	retry, ok := db.paymentRetries[transactionId]
	if !ok {
		return nil, nil
	}
	return retry, nil
}

func (db *MockDB) GetPendingRetries(_ context.Context, now time.Time) ([]*entity.PaymentRetry, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	var result []*entity.PaymentRetry
	for _, retry := range db.paymentRetries {
		if !retry.NextRetryTime.After(now) {
			result = append(result, retry)
		}
	}
	return result, nil
}

func (db *MockDB) GetAllPaymentRetries(_ context.Context) ([]*entity.PaymentRetry, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	result := make([]*entity.PaymentRetry, 0, len(db.paymentRetries))
	for _, retry := range db.paymentRetries {
		result = append(result, retry)
	}
	return result, nil
}

func (db *MockDB) DeletePaymentRetry(_ context.Context, transactionId int) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	delete(db.paymentRetries, transactionId)
	return nil
}

func (db *MockDB) ListMailSubscriptions(_ context.Context) ([]*entity.MailSubscription, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	subs := make([]*entity.MailSubscription, 0, len(db.mailSubscriptions))
	for _, s := range db.mailSubscriptions {
		subs = append(subs, s)
	}
	return subs, nil
}

func (db *MockDB) ListMailSubscriptionsByPeriod(_ context.Context, period string) ([]*entity.MailSubscription, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	var result []*entity.MailSubscription
	for _, s := range db.mailSubscriptions {
		if s.Period == period && s.Enabled && !s.IsAIAnalysis() {
			result = append(result, s)
		}
	}
	return result, nil
}

func (db *MockDB) GetMailSubscription(_ context.Context, id string) (*entity.MailSubscription, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	if s, ok := db.mailSubscriptions[id]; ok {
		return s, nil
	}
	return nil, nil
}

func (db *MockDB) SaveMailSubscription(_ context.Context, sub *entity.MailSubscription) (*entity.MailSubscription, error) {
	db.mux.Lock()
	defer db.mux.Unlock()
	now := time.Now().UTC()
	sub.UpdatedAt = now
	if sub.Id == "" {
		db.seq++
		sub.Id = fmt.Sprintf("mock-%d-%d", now.UnixNano(), db.seq)
		sub.CreatedAt = now
	} else if existing, ok := db.mailSubscriptions[sub.Id]; ok {
		sub.CreatedAt = existing.CreatedAt
	} else {
		return nil, fmt.Errorf("subscription %w", entity.ErrNotFound)
	}
	db.mailSubscriptions[sub.Id] = sub
	return sub, nil
}

func (db *MockDB) DeleteMailSubscription(_ context.Context, id string) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	if _, ok := db.mailSubscriptions[id]; !ok {
		return fmt.Errorf("subscription %w", entity.ErrNotFound)
	}
	delete(db.mailSubscriptions, id)
	return nil
}

func (db *MockDB) ListWebhookSubscribers(_ context.Context) ([]*entity.WebhookSubscriber, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	subs := make([]*entity.WebhookSubscriber, 0, len(db.webhookSubscribers))
	for _, s := range db.webhookSubscribers {
		subs = append(subs, s)
	}
	return subs, nil
}

func (db *MockDB) SaveWebhookSubscriber(_ context.Context, sub *entity.WebhookSubscriber) (*entity.WebhookSubscriber, error) {
	db.mux.Lock()
	defer db.mux.Unlock()
	now := time.Now().UTC()
	sub.UpdatedAt = now
	if sub.Id == "" {
		db.seq++
		sub.Id = fmt.Sprintf("mock-%d-%d", now.UnixNano(), db.seq)
		sub.CreatedAt = now
	} else if existing, ok := db.webhookSubscribers[sub.Id]; ok {
		sub.CreatedAt = existing.CreatedAt
	} else {
		return nil, fmt.Errorf("webhook subscriber %w", entity.ErrNotFound)
	}
	db.webhookSubscribers[sub.Id] = sub
	return sub, nil
}

func (db *MockDB) DeleteWebhookSubscriber(_ context.Context, id string) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	if _, ok := db.webhookSubscribers[id]; !ok {
		return fmt.Errorf("webhook subscriber %w", entity.ErrNotFound)
	}
	delete(db.webhookSubscribers, id)
	return nil
}

func (db *MockDB) GetWebhookOutboxStats(_ context.Context) ([]*entity.WebhookOutboxStats, error) {
	return nil, nil
}

func (db *MockDB) ListWebhookProblemDeliveries(_ context.Context, _ int) ([]*entity.WebhookDeliveryView, error) {
	return nil, nil
}

func (db *MockDB) ErrorSummary(_ context.Context, _, _ time.Time, _ string) ([]*entity.ErrorSummary, error) {
	return nil, nil
}

// --- OAuth ---

func (db *MockDB) SaveOAuthClient(_ context.Context, client *entity.OAuthClient) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	if _, ok := db.oauthClients[client.ClientId]; ok {
		return fmt.Errorf("oauth client %s already exists", client.ClientId)
	}
	db.oauthClients[client.ClientId] = client
	return nil
}

func (db *MockDB) GetOAuthClient(_ context.Context, clientId string) (*entity.OAuthClient, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	return db.oauthClients[clientId], nil
}

func (db *MockDB) SaveOAuthToken(_ context.Context, token *entity.OAuthToken) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	db.oauthTokens[token.Hash] = token
	return nil
}

func (db *MockDB) GetOAuthToken(_ context.Context, hash string) (*entity.OAuthToken, error) {
	db.mux.RLock()
	defer db.mux.RUnlock()
	return db.oauthTokens[hash], nil
}

func (db *MockDB) DeleteOAuthToken(_ context.Context, hash string) (bool, error) {
	db.mux.Lock()
	defer db.mux.Unlock()
	if _, ok := db.oauthTokens[hash]; !ok {
		return false, nil
	}
	delete(db.oauthTokens, hash)
	return true, nil
}

func (db *MockDB) DeleteOAuthGrant(_ context.Context, grantId string) error {
	db.mux.Lock()
	defer db.mux.Unlock()
	for hash, token := range db.oauthTokens {
		if token.GrantId == grantId {
			delete(db.oauthTokens, hash)
		}
	}
	return nil
}
