// Package gok reads the battery and PV data of the gok sites from the
// read-only service API of gok-cs (/api/svc/v1, gok-pi doc/service-api.md).
// The data stay in gok-cs; nothing here is stored.
//
// Every failure to get an answer wraps entity.ErrEnergyUnavailable, and an
// unknown site entity.ErrNotFound, so callers show them instead of zeros.
package gok

import (
	"context"
	"encoding/json"
	"errors"
	"evsys-back/entity"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // site timezones on hosts without zoneinfo
)

const (
	apiPrefix = "/api/svc/v1/"
	// sitesTTL and nowTTL are how long answers are reused: the site list
	// changes with the gok configuration, the readings every few seconds.
	sitesTTL = 5 * time.Minute
	nowTTL   = 15 * time.Second
	// maxBody bounds an answer; a long 15 minute series is the largest.
	maxBody = 16 << 20
	// heavyTimeout bounds the calls that read minute history (series,
	// energy, sessions); the configured timeout bounds sites and now.
	heavyTimeout = 25 * time.Second
)

type Config struct {
	Url     string
	Token   string
	Timeout time.Duration
}

type cached[T any] struct {
	value   T
	expires time.Time
}

type Client struct {
	base    string
	token   string
	http    *http.Client
	timeout time.Duration
	now     func() time.Time

	mu    sync.Mutex
	sites *cached[[]Site]
	nows  map[string]cached[*Now]
}

func New(conf Config) (*Client, error) {
	base := strings.TrimRight(conf.Url, "/")
	if base == "" || conf.Token == "" {
		return nil, fmt.Errorf("gok url and token are required")
	}
	if u, err := url.Parse(base); err != nil || !u.IsAbs() {
		return nil, fmt.Errorf("gok url %q is not an absolute URL", conf.Url)
	}
	timeout := conf.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Client{
		base:    base,
		token:   conf.Token,
		http:    &http.Client{},
		timeout: timeout,
		now:     time.Now,
		nows:    make(map[string]cached[*Now]),
	}, nil
}

// Sites returns every site gok-cs knows.
func (c *Client) Sites(ctx context.Context) ([]Site, error) {
	c.mu.Lock()
	if c.sites != nil && c.now().Before(c.sites.expires) {
		sites := c.sites.value
		c.mu.Unlock()
		return sites, nil
	}
	c.mu.Unlock()

	var answer struct {
		Sites []Site `json:"sites"`
	}
	if err := c.get(ctx, "sites", nil, c.timeout, &answer); err != nil {
		return nil, err
	}
	if answer.Sites == nil {
		answer.Sites = []Site{}
	}
	c.mu.Lock()
	c.sites = &cached[[]Site]{value: answer.Sites, expires: c.now().Add(sitesTTL)}
	c.mu.Unlock()
	return answer.Sites, nil
}

// Now returns the latest readings of a site.
func (c *Client) Now(ctx context.Context, agentId string) (*Now, error) {
	c.mu.Lock()
	if hit, ok := c.nows[agentId]; ok && c.now().Before(hit.expires) {
		c.mu.Unlock()
		return hit.value, nil
	}
	c.mu.Unlock()

	var now Now
	if err := c.get(ctx, "sites/"+url.PathEscape(agentId)+"/now", nil, c.timeout, &now); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.nows[agentId] = cached[*Now]{value: &now, expires: c.now().Add(nowTTL)}
	c.mu.Unlock()
	return &now, nil
}

// Series returns mean powers per interval of bucket: 15m, 1h or 1d.
func (c *Client) Series(ctx context.Context, agentId string, from, to time.Time, bucket string) (*Series, error) {
	q := rangeQuery(from, to)
	q.Set("bucket", bucket)
	var s Series
	if err := c.get(ctx, "sites/"+url.PathEscape(agentId)+"/series", q, c.heavy(), &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// Energy returns the energy totals over [from, to).
func (c *Client) Energy(ctx context.Context, agentId string, from, to time.Time) (*Energy, error) {
	var e Energy
	if err := c.get(ctx, "sites/"+url.PathEscape(agentId)+"/energy", rangeQuery(from, to), c.heavy(), &e); err != nil {
		return nil, err
	}
	return &e, nil
}

// Sessions returns the battery sessions that started in [from, to), one page.
func (c *Client) Sessions(ctx context.Context, agentId string, from, to time.Time, limit, offset int) (*Sessions, error) {
	q := rangeQuery(from, to)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("offset", strconv.Itoa(offset))
	var s Sessions
	if err := c.get(ctx, "sites/"+url.PathEscape(agentId)+"/sessions", q, c.heavy(), &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func rangeQuery(from, to time.Time) url.Values {
	q := url.Values{}
	q.Set("from", from.UTC().Format(time.RFC3339))
	q.Set("to", to.UTC().Format(time.RFC3339))
	return q
}

func (c *Client) heavy() time.Duration { return max(c.timeout, heavyTimeout) }

func (c *Client) get(ctx context.Context, path string, query url.Values, timeout time.Duration, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	target := c.base + apiPrefix + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("gok request: %w", err)
	}
	req.Header.Set("Authorization", "Token "+c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: gok-cs %s: %v", entity.ErrEnergyUnavailable, path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return fmt.Errorf("%w: gok-cs %s: %v", entity.ErrEnergyUnavailable, path, err)
	}
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound && path == "sites":
		// gok-cs answers 404 everywhere while its service API is off
		return fmt.Errorf("%w: gok-cs sites: 404, service API disabled or wrong url", entity.ErrEnergyUnavailable)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("gok site %w (gok-cs %s: 404)", entity.ErrNotFound, path)
	case resp.StatusCode == http.StatusBadRequest:
		return fmt.Errorf("%w: gok-cs refused it: %s", entity.ErrEnergyQuery, errorText(body))
	default:
		return fmt.Errorf("%w: gok-cs %s: status %d %s", entity.ErrEnergyUnavailable, path, resp.StatusCode, errorText(body))
	}
	if err = json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: gok-cs %s: unreadable answer: %v", entity.ErrEnergyUnavailable, path, err)
	}
	return nil
}

// errorText takes the message out of a gok-cs error answer, which is JSON
// with an error field or plain text.
func errorText(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return e.Error
	}
	text := strings.TrimSpace(string(body))
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}

// IsUnavailable reports whether err means gok-cs could not be read.
func IsUnavailable(err error) bool { return errors.Is(err, entity.ErrEnergyUnavailable) }
