package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"evsys-back/config"
	"evsys-back/entity"
	"evsys-back/impl/authenticator"
	"evsys-back/impl/core"
	"evsys-back/impl/database"
	databasemock "evsys-back/impl/database-mock"
	"evsys-back/impl/redsys"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	orderTestDatabase = "evsys_back_order_test"
)

var redsysKey = base64.StdEncoding.EncodeToString([]byte("test-key-of-24-bytes-abc"))

type orderRepo interface {
	core.Repository
	authenticator.Repository
}

type orderFixture struct {
	db      orderRepo
	url     string
	refunds chan struct{} // a request to the Redsys REST API
}

// newOrderFixture has a victim (token admin) and a driver (token user), a
// failed session of each and three orders of the victim's: 2001 card
// enrollment open, 2002 closed, 2003 of the session, open.
func newOrderFixture(t *testing.T, db orderRepo, addUser func(*entity.User), addSession func(*entity.Transaction)) *orderFixture {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	addUser(&entity.User{Username: "victim", UserId: "uid-victim", Token: adminApiToken})
	addUser(&entity.User{Username: "driver", UserId: "uid-driver", Token: userApiToken})
	for id, tag := range map[int]string{71: "victim", 72: "driver"} {
		addSession(&entity.Transaction{TransactionId: id, IsFinished: true, PaymentAmount: 900, PaymentBilled: 900, PaymentError: "0190",
			UserTag: &entity.UserTag{UserId: "uid-" + tag, Username: tag}})
	}
	opened := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	for _, o := range []*entity.PaymentOrder{
		{Order: 2001, Currency: "978"},
		{Order: 2002, Currency: "978", IsCompleted: true, Result: "0000", TimeClosed: opened},
		{Order: 2003, TransactionId: 71, Amount: 900},
	} {
		o.UserId, o.UserName, o.TimeOpened = "uid-victim", "victim", opened.Add(time.Duration(o.Order)*time.Second)
		require.NoError(t, db.SavePaymentOrder(ctx, o))
	}
	require.NoError(t, db.SavePaymentMethod(ctx, &entity.PaymentMethod{Identifier: "victims-card-token", UserId: "uid-victim", UserName: "victim", FailCount: 3}))
	require.NoError(t, db.SavePaymentMethod(ctx, &entity.PaymentMethod{Identifier: "drivers-card-token", UserId: "uid-driver", UserName: "driver"}))

	f := &orderFixture{db: db, refunds: make(chan struct{}, 10)}
	rest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.refunds <- struct{}{}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(rest.Close)
	c := core.New(log, db)
	c.SetAuth(authenticator.New(log, db))
	c.SetRedsys(redsys.NewClient(redsys.Config{MerchantCode: "999008881", Terminal: "1", SecretKey: redsysKey, Currency: "978",
		RestApiUrl: rest.URL, FormUrl: "https://redsys.test/form", NotifyUrl: "https://back.test/notify"}, log))
	srv := httptest.NewServer(NewServer(&config.Config{}, log, c, nil).httpServer.Handler)
	t.Cleanup(srv.Close)
	f.url = srv.URL + "/api/v1/payment/"
	return f
}

// onEachDatabase runs the test on the mock and, with MONGO_TEST_URI, MongoDB.
func onEachDatabase(t *testing.T, test func(t *testing.T, f *orderFixture)) {
	t.Run("mock", func(t *testing.T) {
		db := databasemock.NewMockDB()
		test(t, newOrderFixture(t, db, db.SeedUser, db.SeedTransaction))
	})
	t.Run("mongo", func(t *testing.T) {
		uri := os.Getenv("MONGO_TEST_URI")
		if uri == "" {
			t.Skip("MONGO_TEST_URI is not set")
		}
		ctx := context.Background()
		client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Disconnect(ctx) })
		raw := client.Database(orderTestDatabase)
		require.NoError(t, raw.Drop(ctx))

		address, err := url.Parse(uri)
		require.NoError(t, err)
		conf := &config.Config{}
		conf.Mongo.Enabled, conf.Mongo.Database = true, orderTestDatabase
		conf.Mongo.Host, conf.Mongo.Port = address.Hostname(), address.Port()
		db, err := database.NewMongoClient(conf)
		require.NoError(t, err)
		insert := func(collection string, doc any) {
			_, err := raw.Collection(collection).InsertOne(ctx, doc)
			require.NoError(t, err)
		}
		test(t, newOrderFixture(t, db,
			func(u *entity.User) { insert("users", u) },
			func(tx *entity.Transaction) { insert("transactions", tx) }))
	})
}

func (f *orderFixture) order(t *testing.T, token, body string) (int, map[string]any) {
	resp, raw := do(t, http.MethodPost, f.url+"order", token, "application/json", body)
	var answer map[string]any
	require.NoError(t, json.Unmarshal(raw, &answer), string(raw))
	return resp.StatusCode, answer
}

// state is everything a request could damage, times in UTC.
func (f *orderFixture) state(t *testing.T) string {
	ctx := context.Background()
	var all []any
	for number := 1990; number < 2030; number++ {
		o, err := f.db.GetPaymentOrder(ctx, number)
		require.NoError(t, err)
		if o != nil {
			o.TimeOpened, o.TimeClosed, o.RefundTime = o.TimeOpened.UTC(), o.TimeClosed.UTC(), o.RefundTime.UTC()
			all = append(all, o)
		}
	}
	for _, id := range []int{71, 72} {
		tx, err := f.db.GetTransaction(ctx, id)
		require.NoError(t, err)
		all = append(all, []any{id, tx.PaymentBilled, tx.PaymentError, tx.PaymentOrder, tx.PaymentOrders})
	}
	for _, user := range []string{"uid-victim", "uid-driver"} {
		cards, err := f.db.GetPaymentMethods(ctx, user)
		require.NoError(t, err)
		all = append(all, cards)
	}
	raw, err := json.Marshal(all)
	require.NoError(t, err)
	return string(raw)
}

const webFields = `,"mode":"web","return_url_ok":"https://app.test/ok","return_url_ko":"https://app.test/ko"`

func TestPaymentOrderRefused(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, f *orderFixture) {
		before := f.state(t)
		var refusal any
		for _, tt := range []struct{ name, body string }{
			{"open order of another user", `{"order":2001,"amount":1,"currency":"978"`},
			{"closed order of another user", `{"order":2002,"amount":1,"currency":"978","is_completed":false`},
			{"session order of another user", `{"order":2003,"amount":1,"currency":"978","transaction_id":71`},
			{"no such order", `{"order":2020,"amount":1,"currency":"978"`},
			{"session of another user", `{"transaction_id":71,"amount":1,"currency":"978"`},
			{"own session for 1 cent", `{"transaction_id":72,"amount":1,"currency":"978"`},
			{"card of another user", `{"identifier":"victims-card-token","amount":1,"currency":"978"`},
		} {
			for mode, end := range map[string]string{"native": "}", "web": webFields + "}"} {
				status, answer := f.order(t, userApiToken, tt.body+end)
				assert.Equal(t, http.StatusBadRequest, status, "%s, %s", tt.name, mode)
				assert.Equal(t, before, f.state(t), "%s, %s", tt.name, mode)
				if tt.body[:9] == `{"order":` {
					// one text, or the numbers could be probed
					if refusal == nil {
						refusal = answer["status_message"]
					}
					assert.Equal(t, refusal, answer["status_message"], tt.name)
				}
			}
		}
	})
}

func TestPaymentOrderOwnNumber(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, f *orderFixture) {
		before := f.state(t)
		for _, body := range []string{
			`{"order":2001,"amount":500,"currency":"840","description":"x","is_completed":true}`,
			`{"order":2001,"amount":500,"currency":"840"` + webFields + `}`,
		} {
			status, answer := f.order(t, adminApiToken, body)
			require.Equal(t, http.StatusOK, status, answer)
			assert.EqualValues(t, 2001, answer["order"])
			assert.EqualValues(t, 0, answer["amount"])
			assert.Equal(t, "978", answer["currency"])
		}
		status, _ := f.order(t, adminApiToken, `{"order":2002,"currency":"978"}`)
		assert.Equal(t, http.StatusBadRequest, status, "own closed order")
		status, _ = f.order(t, adminApiToken, `{"order":2003,"currency":"978"`+webFields+`}`)
		assert.Equal(t, http.StatusBadRequest, status, "no form for a session order")
		assert.Equal(t, before, f.state(t))
	})
}

func TestPaymentOrderServerFields(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, f *orderFixture) {
		status, answer := f.order(t, userApiToken, `{"amount":10,"currency":"978","description":"d","identifier":"drivers-card-token",
			"user_id":"uid-victim","user_name":"victim","is_completed":true,"result":"0000","date":"x","refund_amount":5,"debt":true,
			"refund_time":"2030-01-01T00:00:00Z","time_opened":"2099-01-01T00:00:00Z","time_closed":"2030-01-01T00:00:00Z"}`)
		require.Equal(t, http.StatusOK, status, answer)
		assert.EqualValues(t, 2004, answer["order"])

		got, err := f.db.GetPaymentOrder(context.Background(), 2004)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.WithinDuration(t, time.Now(), got.TimeOpened, time.Minute)
		assert.True(t, got.TimeClosed.IsZero() && got.RefundTime.IsZero())
		got.TimeOpened, got.TimeClosed, got.RefundTime = time.Time{}, time.Time{}, time.Time{}
		assert.Equal(t, &entity.PaymentOrder{Order: 2004, UserId: "uid-driver", UserName: "driver", Amount: 10, Currency: "978",
			Description: "d", Identifier: "drivers-card-token"}, got)
	})
}

// TestPaymentOrderNumbersNotShared: requests at the same moment used to get
// one number, and the later one took over the order.
func TestPaymentOrderNumbersNotShared(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, f *orderFixture) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		owners := map[int]string{}
		for i := range 20 {
			token, owner := userApiToken, "uid-driver"
			if i%2 == 0 {
				token, owner = adminApiToken, "uid-victim"
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				req, _ := http.NewRequest(http.MethodPost, f.url+"order", strings.NewReader(`{"amount":0,"currency":"978"}`))
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("Content-Type", "application/json")
				resp, err := http.DefaultClient.Do(req)
				if !assert.NoError(t, err) {
					return
				}
				defer resp.Body.Close()
				var answer entity.PaymentOrder
				assert.NoError(t, json.NewDecoder(resp.Body).Decode(&answer))
				mu.Lock()
				owners[answer.Order] = owner
				mu.Unlock()
			}()
		}
		wg.Wait()
		assert.Len(t, owners, 20)
		opened := map[int64]int{}
		for number, owner := range owners {
			stored, err := f.db.GetPaymentOrder(context.Background(), number)
			require.NoError(t, err)
			assert.Equal(t, owner, stored.UserId, number)
			opened[stored.TimeOpened.UnixMilli()] = number
		}
		assert.Len(t, opened, 20, "orders of one millisecond hide the last number")
	})
}

// TestCardEnrollment is the whole way of a card: the order as each client asks
// for it, the signed Redsys notification, the card on the user's list.
func TestCardEnrollment(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		amount     int
		web        bool
	}{
		{"android", `{"order":0,"amount":10,"currency":"978","description":"Solicitud de referencia de pago","transaction_type":"0",
			"authorization_code":"","original_order":"","payment_method_id":"","identifier":"","transaction_id":0}`, 10, false},
		{"wattbrews-web", `{"amount":0,"currency":"978","description":"Card registration","mode":"web","language":"002",
			"return_url_ok":"https://app.test/profile/payment/redsys-return?result=ok","return_url_ko":"https://app.test/profile/payment/redsys-return?result=ko"}`, 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			onEachDatabase(t, func(t *testing.T, f *orderFixture) {
				ctx := context.Background()
				status, answer := f.order(t, userApiToken, tt.body)
				require.Equal(t, http.StatusOK, status, answer)
				assert.EqualValues(t, 2004, answer["order"])
				for _, field := range []string{"transaction_id", "user_id", "user_name", "amount", "currency", "description", "identifier",
					"is_completed", "result", "date", "time_opened", "time_closed", "refund_amount", "refund_time"} {
					assert.Contains(t, answer, field)
				}
				if tt.web {
					assert.Equal(t, "https://redsys.test/form", answer["form_url"])
					assert.Equal(t, "web", answer["mode"])
					assert.Equal(t, "002", answer["language"])
					raw, err := base64.StdEncoding.DecodeString(answer["Ds_MerchantParameters"].(string))
					require.NoError(t, err)
					var form map[string]string
					require.NoError(t, json.Unmarshal(raw, &form))
					assert.Equal(t, "000000002004", form["DS_MERCHANT_ORDER"])
					assert.Equal(t, "0", form["DS_MERCHANT_AMOUNT"])
					assert.NoError(t, redsys.VerifySignature(answer["Ds_MerchantParameters"].(string), answer["Ds_Signature"].(string), redsysKey, "000000002004"))
				} else {
					assert.NotContains(t, answer, "form_url")
				}

				params, err := json.Marshal(map[string]string{"Ds_Order": "000000002004", "Ds_Amount": fmt.Sprint(tt.amount), "Ds_Currency": "978",
					"Ds_Response": "0000", "Ds_TransactionType": "0", "Ds_Merchant_Identifier": "a-new-card-token", "Ds_Merchant_Cof_Txnid": "cof", "Ds_ExpiryDate": "4912"})
				require.NoError(t, err)
				encoded := base64.StdEncoding.EncodeToString(params)
				signature, err := redsys.GenerateSignature(encoded, redsysKey, "000000002004")
				require.NoError(t, err)
				resp, body := do(t, http.MethodPost, f.url+"notify", "", "application/x-www-form-urlencoded",
					url.Values{"Ds_MerchantParameters": {encoded}, "Ds_Signature": {signature}, "Ds_SignatureVersion": {"HMAC_SHA256_V1"}}.Encode())
				require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

				has := func(user string) bool {
					cards, _ := f.db.GetPaymentMethods(ctx, user)
					for _, card := range cards {
						if card.Identifier == "a-new-card-token" {
							return true
						}
					}
					return false
				}
				require.Eventually(t, func() bool { return has("uid-driver") }, 5*time.Second, 20*time.Millisecond)
				assert.False(t, has("uid-victim"))
				if tt.amount > 0 {
					select {
					case <-f.refunds:
					case <-time.After(5 * time.Second):
						t.Error("the enrollment charge was not refunded")
					}
				}
				stored, err := f.db.GetPaymentOrder(ctx, 2004)
				require.NoError(t, err)
				assert.True(t, stored.IsCompleted)
			})
		})
	}
}
