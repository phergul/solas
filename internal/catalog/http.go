package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/phergul/solas/internal/safeio"
)

var defaultCatalogHTTPClient = &http.Client{Timeout: 20 * time.Second}

func (c *Client) getJSONConditional(ctx context.Context, rawURL, etag string, dst any) (newETag string, notModified bool, err error) {
	body, newETag, notModified, err := c.doGetConditional(ctx, rawURL, "application/vnd.github+json", etag)
	if err != nil || notModified {
		return newETag, notModified, err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return "", false, fmt.Errorf("decode %s: %w", rawURL, err)
	}
	return newETag, false, nil
}

func (c *Client) getTextConditional(ctx context.Context, rawURL, etag string) (text, newETag string, notModified bool, err error) {
	body, newETag, notModified, err := c.doGetConditional(ctx, rawURL, "text/plain, text/markdown;q=0.9, */*;q=0.8", etag)
	if err != nil || notModified {
		return "", newETag, notModified, err
	}
	return string(body), newETag, false, nil
}

func (c *Client) githubToken() string {
	if tok := strings.TrimSpace(c.GitHubToken); tok != "" {
		return tok
	}
	return strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
}

func isGitHubAPIURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "https") && strings.EqualFold(u.Hostname(), "api.github.com")
}

func (c *Client) doGetConditional(ctx context.Context, rawURL, accept, etag string) ([]byte, string, bool, error) {
	if err := safeio.ValidateHTTPSURL(rawURL); err != nil {
		return nil, "", false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("build request %s: %w", rawURL, err)
	}
	ua := c.UserAgent
	if ua == "" {
		ua = safeio.UserAgent
	}
	req.Header.Set("User-Agent", ua)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if strings.TrimSpace(etag) != "" {
		req.Header.Set("If-None-Match", strings.TrimSpace(etag))
	}
	if tok := c.githubToken(); tok != "" && isGitHubAPIURL(rawURL) {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	hc := c.HTTPClient
	if hc == nil {
		hc = defaultCatalogHTTPClient
	}
	hc = safeio.NoDowngradeClient(hc)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", false, fmt.Errorf("GET %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	respETag := strings.TrimSpace(resp.Header.Get("ETag"))
	if resp.StatusCode == http.StatusNotModified {
		if respETag == "" {
			respETag = strings.TrimSpace(etag)
		}
		return nil, respETag, true, nil
	}

	if resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0") {
		resetHint := ""
		if rawReset := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset")); rawReset != "" {
			if unixSec, parseErr := strconv.ParseInt(rawReset, 10, 64); parseErr == nil && unixSec > 0 {
				resetHint = fmt.Sprintf(", resets at %s", time.Unix(unixSec, 0).UTC().Format(time.RFC3339))
			}
		}
		return nil, "", false, fmt.Errorf("%w: GET %s (HTTP %d%s; set GITHUB_TOKEN for higher limits)", ErrRateLimited, rawURL, resp.StatusCode, resetHint)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, "", false, fmt.Errorf("GET %s: HTTP %d", rawURL, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogResponseBytes+1))
	if err != nil {
		return nil, "", false, fmt.Errorf("read %s: %w", rawURL, err)
	}
	if int64(len(data)) > maxCatalogResponseBytes {
		return nil, "", false, fmt.Errorf("GET %s: response exceeded %d bytes", rawURL, maxCatalogResponseBytes)
	}
	return data, respETag, false, nil
}
