package safeio

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// UserAgent is the default HTTP User-Agent sent by Solas network clients.
const UserAgent = "Solas/0.1"

// ValidateHTTPSURL ensures rawURL uses https (or loopback http for local tests).
func ValidateHTTPSURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid URL %q", rawURL)
	}
	return ValidateParsedHTTPSURL(u, rawURL)
}

// ValidateParsedHTTPSURL validates an already-parsed URL for HTTPS (or loopback HTTP).
func ValidateParsedHTTPSURL(u *url.URL, rawURL string) error {
	if u == nil || u.Host == "" {
		return fmt.Errorf("invalid URL %q", rawURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "127.0.0.1" || host == "localhost" || host == "::1" {
			return nil
		}
		return fmt.Errorf("insecure HTTP URL rejected: %s", rawURL)
	default:
		return fmt.Errorf("unsupported URL scheme %q in %s", u.Scheme, rawURL)
	}
}

// NoDowngradeClient returns a shallow copy of hc with CheckRedirect hardened to:
//   - cap redirects at 10
//   - reject HTTPS -> non-HTTPS downgrades
//   - strip Authorization headers on cross-host redirects
//   - validate redirect targets with ValidateParsedHTTPSURL
//   - preserve and invoke any caller-provided CheckRedirect
func NoDowngradeClient(hc *http.Client) *http.Client {
	origCheckRedirect := hc.CheckRedirect
	clone := *hc
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if len(via) > 0 && strings.EqualFold(via[len(via)-1].URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
			return fmt.Errorf("refusing HTTPS downgrade redirect to %s", req.URL)
		}
		if len(via) > 0 && !strings.EqualFold(via[0].URL.Host, req.URL.Host) {
			req.Header.Del("Authorization")
		}
		if err := ValidateParsedHTTPSURL(req.URL, req.URL.String()); err != nil {
			return err
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(req, via)
		}
		return nil
	}
	return &clone
}
