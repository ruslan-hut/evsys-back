// Package nomadus reads the roaming tariffs from the service API of Nomadus
// (GET /svc/v1/tariffs), the OCPI service that owns them. Nothing is stored
// here beyond the last good answer, kept in memory.
//
// The answer goes to a public page that partner contracts refer to, so a list
// that is empty or holds a price that is not positive counts as a failure.
package nomadus

import (
	"context"
	"encoding/json"
	"evsys-back/entity"
	"evsys-back/internal/lib/sl"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	tariffsPath = "/svc/v1/tariffs"
	// tariffsTTL is how long an answer is reused.
	tariffsTTL = 5 * time.Minute
	// retryGap is the rest after a failure: the endpoint is open to anyone,
	// and its callers must not wait for a dead Nomadus one after another.
	retryGap = 30 * time.Second
	// defaultTimeout stays under the 5 seconds of a REST request.
	defaultTimeout = 3 * time.Second
	maxBody        = 1 << 20

	energyComponent = "ENERGY"
)

type Config struct {
	Url     string
	Token   string
	Timeout time.Duration
}

type Client struct {
	url     string
	token   string
	http    *http.Client
	timeout time.Duration
	now     func() time.Time
	log     *slog.Logger

	// mu is held during a request to Nomadus, which keeps it to one at a time.
	mu      sync.Mutex
	tariffs []entity.RoamingTariff // last good answer, nil before the first
	lastErr error                  // failure of the last request, nil if it succeeded
	next    time.Time              // no request to Nomadus before this
}

func New(conf Config, log *slog.Logger) (*Client, error) {
	base := strings.TrimRight(conf.Url, "/")
	if base == "" || conf.Token == "" {
		return nil, fmt.Errorf("nomadus url and token are required")
	}
	if u, err := url.Parse(base); err != nil || !u.IsAbs() || u.Host == "" {
		return nil, fmt.Errorf("nomadus url %q is not an absolute URL", conf.Url)
	}
	timeout := conf.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Client{
		url:     base + tariffsPath,
		token:   conf.Token,
		http:    &http.Client{},
		timeout: timeout,
		now:     time.Now,
		log:     log.With(sl.Module("impl.nomadus")),
	}, nil
}

// Tariffs returns the roaming tariffs, at most tariffsTTL old while Nomadus
// answers. When it does not, the last good answer is returned however old;
// without one the error wraps entity.ErrRoamingUnavailable. The slice is
// shared between callers and must not be changed.
func (c *Client) Tariffs(ctx context.Context) ([]entity.RoamingTariff, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.now().Before(c.next) {
		// The result serves every caller, so one that leaves does not cancel it.
		tariffs, err := c.fetch(context.WithoutCancel(ctx))
		c.lastErr = err
		if err != nil {
			c.next = c.now().Add(retryGap)
			c.log.Warn("reading roaming tariffs", slog.Bool("last_answer_served", c.tariffs != nil), sl.Err(err))
		} else {
			c.next = c.now().Add(tariffsTTL)
			c.tariffs = tariffs
		}
	}
	if c.tariffs == nil {
		return nil, c.lastErr
	}
	return c.tariffs, nil
}

// tariff is the part of the OCPI 2.1.1 tariff that is read.
type tariff struct {
	Id       string `json:"id"`
	Currency string `json:"currency"`
	Elements []struct {
		PriceComponents []struct {
			Type  string  `json:"type"`
			Price float64 `json:"price"`
		} `json:"price_components"`
	} `json:"elements"`
	LastUpdated string `json:"last_updated"`
}

// pricePerKwh sums the energy components, as Nomadus does when it bills a
// session (Tariff.PricePerKwh, Cdr.SetTariff there). Other components are not
// billed by Nomadus and are left out.
func (t *tariff) pricePerKwh() float64 {
	var total float64
	for _, e := range t.Elements {
		for _, p := range e.PriceComponents {
			if p.Type == energyComponent {
				total += p.Price
			}
		}
	}
	return total
}

func (c *Client) fetch(ctx context.Context) ([]entity.RoamingTariff, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil, unavailable("request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, unavailable("%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, unavailable("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, unavailable("%v", err)
	}
	var answer struct {
		Tariffs []tariff `json:"tariffs"`
	}
	if err = json.Unmarshal(body, &answer); err != nil {
		return nil, unavailable("unreadable answer: %v", err)
	}
	if len(answer.Tariffs) == 0 {
		return nil, unavailable("no tariffs in the answer")
	}
	list := make([]entity.RoamingTariff, 0, len(answer.Tariffs))
	for _, t := range answer.Tariffs {
		price := t.pricePerKwh()
		if t.Id == "" || t.Currency == "" || price <= 0 {
			return nil, unavailable("tariff %q: price %v %q per kWh", t.Id, price, t.Currency)
		}
		item := entity.RoamingTariff{Id: t.Id, Currency: t.Currency, PricePerKwh: price}
		if updated, err := time.Parse(time.RFC3339, t.LastUpdated); err == nil {
			updated = updated.UTC()
			item.LastUpdated = &updated
		}
		list = append(list, item)
	}
	return list, nil
}

func unavailable(format string, args ...any) error {
	return fmt.Errorf("%w: nomadus: %s", entity.ErrRoamingUnavailable, fmt.Sprintf(format, args...))
}
