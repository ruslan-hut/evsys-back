package websocket

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"evsys-back/entity"
	"evsys-back/impl/core"
	database_mock "evsys-back/impl/database-mock"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// P-245: a refused or failed StartTransaction over a real WebSocket, with the
// real Core deciding and fakes for Redsys and the central system.

const (
	wsStartCp   = "PE00001"
	wsStartCard = "card-7f3a9c"
	wsStartTag  = "tag-" + wsOwnerId // testCore.UserTag of the owner
	wsDebtTx    = 8501
	wsDecline   = "SIS0334"
	wsCSDetail  = "charge point PE00001 not connected"
)

// declineRedsys declines every MIT payment.
type declineRedsys struct{}

func (declineRedsys) Pay(_ context.Context, req core.PayRequest) (*core.CaptureResponse, error) {
	return &core.CaptureResponse{Success: false, ErrorCode: wsDecline, Order: req.OrderNumber, Amount: strconv.Itoa(req.Amount)}, nil
}
func (declineRedsys) Capture(context.Context, core.CaptureRequest) (*core.CaptureResponse, error) {
	return &core.CaptureResponse{Success: true}, nil
}
func (declineRedsys) Cancel(context.Context, core.CaptureRequest) (*core.CaptureResponse, error) {
	return &core.CaptureResponse{Success: true}, nil
}
func (declineRedsys) Preauthorize(context.Context, core.PreauthorizeRequest) (*core.CaptureResponse, error) {
	return &core.CaptureResponse{Success: true}, nil
}
func (declineRedsys) Refund(context.Context, core.RefundRequest) (*core.CaptureResponse, error) {
	return &core.CaptureResponse{Success: true}, nil
}
func (declineRedsys) BuildEntryForm(core.EntryFormRequest) (*core.EntryFormResponse, error) {
	return &core.EntryFormResponse{}, nil
}
func (declineRedsys) VerifyNotification(string, string, string) error { return nil }

// failingCS refuses every command, as for a station that is offline.
type failingCS struct {
	countingCS
}

func (f *failingCS) SendCommand(command *entity.CentralSystemCommand) *entity.CentralSystemResponse {
	f.countingCS.SendCommand(command)
	return &entity.CentralSystemResponse{Status: entity.Error, Info: wsCSDetail}
}

// startStatusReader counts the starts that are waited for.
type startStatusReader struct {
	testStatusReader
	starts atomic.Int32
}

func (s *startStatusReader) SaveStatus(userId string, stage entity.Stage, transactionId int) (time.Time, error) {
	if stage == entity.StageStart {
		s.starts.Add(1)
	}
	return s.testStatusReader.SaveStatus(userId, stage, transactionId)
}

type startSetup struct {
	cards     []*entity.PaymentMethod
	debt      bool // a finished session not charged yet; Redsys declines
	csFails   bool
	paymentId string // the card chosen in the app
	freePlan  bool   // the owner is on an active plan that costs nothing
}

func newStartServer(t *testing.T, s startSetup) (*httptest.Server, *countingCS, *startStatusReader) {
	t.Helper()
	ctx := context.Background()
	db := database_mock.NewMockDB()
	tag := &entity.UserTag{UserId: wsOwnerId, IdTag: wsStartTag, Username: "owner"}
	require.NoError(t, db.AddUserTag(ctx, tag))
	if s.freePlan {
		db.SeedPaymentPlan(&entity.PaymentPlan{PlanId: "free", IsActive: true})
		db.SeedUser(&entity.User{Username: tag.Username, UserId: wsOwnerId, PaymentPlan: "free"})
	}
	for _, card := range s.cards {
		card.UserId = wsOwnerId
		require.NoError(t, db.SavePaymentMethod(ctx, card))
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cr := core.New(logger, db)
	if s.debt {
		db.SeedTransaction(&entity.Transaction{
			TransactionId: wsDebtTx, ChargePointId: wsStartCp, ConnectorId: 1, IdTag: wsStartTag, IsFinished: true,
			MeterStop: 41607, PaymentAmount: 1872, UserTag: tag,
		})
		cr.SetRedsys(declineRedsys{})
	}
	var cs *countingCS
	if s.csFails {
		f := &failingCS{}
		cr.SetCentralSystem(f)
		cs = &f.countingCS
	} else {
		cs = &countingCS{}
		cr.SetCentralSystem(cs)
	}

	sr := &startStatusReader{}
	pool := NewPool(logger)
	go pool.Start()
	upgrader := gws.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		NewClient(conn, pool, stopCore{cr}, sr, logger).Start()
	}))
	t.Cleanup(srv.Close)
	return srv, cs, sr
}

func (c *wsConn) sendStart(token, paymentId string) {
	c.t.Helper()
	require.NoError(c.t, c.conn.WriteJSON(map[string]any{
		"token": token, "command": entity.StartTransaction,
		"charge_point_id": wsStartCp, "connector_id": 1, "payment_method_id": paymentId,
	}))
}

func startStage(status entity.ResponseStatus) func(map[string]any) bool {
	return func(r map[string]any) bool {
		return r["stage"] == string(entity.Start) && r["status"] == string(status)
	}
}

func goodCard() *entity.PaymentMethod {
	return &entity.PaymentMethod{Identifier: wsStartCard, CofTid: "cof", ExpiryDate: "3012", IsDefault: true}
}

func TestStartTransactionRefusal(t *testing.T) {
	soon := time.Now().AddDate(0, 0, 10).Format("0601") // YYMM, expires this or next month
	cases := []struct {
		name   string
		setup  startSetup
		reason error
		sent   int // commands that reached the central system
	}{
		{"no card", startSetup{}, core.ErrNoPaymentMethod, 0},
		{"only card has failed payments", startSetup{cards: []*entity.PaymentMethod{
			{Identifier: wsStartCard, CofTid: "cof", ExpiryDate: "3012", FailCount: 2}}}, core.ErrNoPaymentMethod, 0},
		{"chosen card has failed payments", startSetup{paymentId: wsStartCard, cards: []*entity.PaymentMethod{
			{Identifier: wsStartCard, CofTid: "cof", ExpiryDate: "3012", FailCount: 1}}}, core.ErrCardFailed, 0},
		{"chosen card expires soon", startSetup{paymentId: wsStartCard, cards: []*entity.PaymentMethod{
			{Identifier: wsStartCard, CofTid: "cof", ExpiryDate: soon}}}, core.ErrCardExpiring, 0},
		{"chosen card is not the user's", startSetup{paymentId: "card-unknown", cards: []*entity.PaymentMethod{goodCard()}},
			core.ErrCardNotFound, 0},
		{"previous session declined", startSetup{debt: true, cards: []*entity.PaymentMethod{goodCard()}},
			core.ErrUnpaidSession, 0},
		{"central system refuses", startSetup{csFails: true, cards: []*entity.PaymentMethod{goodCard()}},
			core.ErrStationUnavailable, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, cs, sr := newStartServer(t, tc.setup)
			c := dial(t, srv)
			c.signIn("tok-owner")
			c.sendStart("tok-owner", tc.setup.paymentId)

			r := c.next(startStage(entity.Error))
			assert.Equal(t, core.StartRefusalInfo(tc.reason), r["info"])
			assert.EqualValues(t, -1, r["id"], "the same id as the waiting messages of a start")
			for _, internal := range []string{wsStartTag, wsStartCard, "card-unknown", wsDecline, strconv.Itoa(wsDebtTx), wsCSDetail} {
				assert.NotContains(t, r["info"], internal)
			}
			assert.Equal(t, tc.sent, cs.count())
			// nothing is waited for: no waiting, no timeout later
			assert.Zero(t, sr.starts.Load(), "no start listener")
			c.none(300*time.Millisecond, func(r map[string]any) bool { return r["stage"] == string(entity.Start) })
		})
	}
}

func TestStartTransactionAccepted(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup startSetup
	}{
		{"card on file", startSetup{cards: []*entity.PaymentMethod{goodCard()}}},
		{"free plan, no card", startSetup{freePlan: true}}, // P-251
	} {
		t.Run(tc.name, func(t *testing.T) { testStartAccepted(t, tc.setup) })
	}
}

func testStartAccepted(t *testing.T, setup startSetup) {
	srv, cs, sr := newStartServer(t, setup)
	c := dial(t, srv)
	c.signIn("tok-owner")
	c.sendStart("tok-owner", "")

	r := c.next(startStage(entity.Waiting))
	assert.EqualValues(t, -1, r["id"])
	assert.Equal(t, 1, cs.count())
	assert.EqualValues(t, 1, sr.starts.Load())
	c.none(300*time.Millisecond, startStage(entity.Error))
}
