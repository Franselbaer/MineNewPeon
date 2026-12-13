// Package fetch downloads files from GitHub: https only, allowed hosts only (also after redirects), with a size limit.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Fetcher struct {
	Client *http.Client
	// AllowURL decides which addresses may be downloaded from. Default: GitHub over https only.
	AllowURL func(*url.URL) bool
}

// DefaultAllow allows https to GitHub only.
func DefaultAllow(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "github.com" || h == "api.github.com" || strings.HasSuffix(h, ".githubusercontent.com")
}

func (f *Fetcher) client() *http.Client {
	if f.Client != nil {
		return f.Client
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

// Allow checks an address against the list.
func (f *Fetcher) Allow(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	ok := DefaultAllow
	if f.AllowURL != nil {
		ok = f.AllowURL
	}
	if !ok(u) {
		return nil, fmt.Errorf("address not allowed: %s", u.Host)
	}
	return u, nil
}

// Get opens the address; the reader returns at most limit+1 bytes (so the caller can detect an overlong body).
func (f *Fetcher) Get(ctx context.Context, raw string, limit int64) (io.ReadCloser, error) {
	if _, err := f.Allow(raw); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/octet-stream, application/vnd.github+json")
	c := *f.client()
	// Check redirects (GitHub redirects downloads to githubusercontent.com) against the same list.
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return errors.New("too many redirects")
		}
		_, err := f.Allow(r.URL.String())
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			// GitHub answers 403 when the unauthenticated limit (60 requests per hour and public address) is used up.
			return nil, fmt.Errorf("HTTP %d from %s (probably the request limit for this network address, try again in a while)", resp.StatusCode, req.URL.Host)
		}
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, req.URL.Host)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, limit+1), resp.Body}, nil
}

// ReadAll loads the whole response into memory (at most limit bytes).
func (f *Fetcher) ReadAll(ctx context.Context, raw string, limit int64) ([]byte, error) {
	rc, err := f.Get(ctx, raw, limit)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("response too large")
	}
	return b, nil
}
