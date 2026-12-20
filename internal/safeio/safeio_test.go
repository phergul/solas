package safeio

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAtomicJSONAndReaderWrites(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "sub", "data.json")

	type sample struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}

	var empty sample
	exists, err := ReadJSON(jsonPath, &empty)
	if err != nil || exists {
		t.Fatalf("ReadJSON missing = (%v, %v), want (false, nil)", exists, err)
	}

	want := sample{Name: "solas", Count: 42}
	if err := WriteJSONAtomic(jsonPath, want, 0o644); err != nil {
		t.Fatalf("WriteJSONAtomic: %v", err)
	}
	var got sample
	exists, err = ReadJSON(jsonPath, &got)
	if err != nil || !exists || got != want {
		t.Fatalf("ReadJSON = (%+v, %v, %v), want (%+v, true, nil)", got, exists, err, want)
	}

	// WriteReaderAtomicLimit enforces size caps and computes SHA256.
	binPath := filepath.Join(dir, "blob.bin")
	sha, n, err := WriteReaderAtomicLimit(binPath, bytes.NewReader([]byte("hello")), 0o644, 5)
	if err != nil || n != 5 || len(sha) != 64 {
		t.Fatalf("WriteReaderAtomicLimit valid = (%q, %d, %v)", sha, n, err)
	}
	if _, _, err := WriteReaderAtomicLimit(filepath.Join(dir, "too-big.bin"), bytes.NewReader([]byte("123456")), 0o644, 5); err == nil {
		t.Fatalf("expected size limit error")
	}
}

func TestXDGHelpersRequireAbsolutePaths(t *testing.T) {
	abs := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", abs)
	got, err := XDGConfigHome()
	if err != nil || got != abs {
		t.Fatalf("XDGConfigHome absolute = (%q, %v), want %q", got, err, abs)
	}

	t.Setenv("XDG_DATA_HOME", "relative/path")
	gotData, err := XDGDataHome()
	if err != nil {
		t.Fatalf("XDGDataHome relative fallback: %v", err)
	}
	if !filepath.IsAbs(gotData) || strings.HasSuffix(gotData, "relative/path") {
		t.Fatalf("XDGDataHome accepted relative path: %q", gotData)
	}
}

func TestPathAndAppIDValidation(t *testing.T) {
	if id, err := ValidateAppID(" 1091500 "); err != nil || id != "1091500" {
		t.Fatalf("ValidateAppID valid = (%q, %v)", id, err)
	}
	for _, bad := range []string{"", "   ", "../1091500", "109/1500", "109 1500"} {
		if _, err := ValidateAppID(bad); !errors.Is(err, ErrInvalidAppID) {
			t.Errorf("ValidateAppID(%q) err = %v, want ErrInvalidAppID", bad, err)
		}
	}

	if !IsValidFilename("dxgi.dll") || IsValidFilename("../dxgi.dll") || IsValidFilename("bad\x00.dll") || IsValidFilename(".") {
		t.Errorf("IsValidFilename invariant failed")
	}
	if got := NormalizeRelPath("bin/x64/game.exe"); got != "bin/x64/game.exe" {
		t.Errorf("NormalizeRelPath valid = %q", got)
	}
	if got := NormalizeRelPath("bin/../escape.exe"); got != "" {
		t.Errorf("NormalizeRelPath traversal = %q, want empty", got)
	}
}

func TestCheckExecutable(t *testing.T) {
	dir := t.TempDir()
	if IsExecutableFile(dir) {
		t.Fatalf("directory must not be considered executable")
	}
	f := filepath.Join(dir, "tool")
	if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsExecutableFile(f) {
		t.Fatalf("non-executable file reported as executable")
	}
	if err := os.Chmod(f, 0o755); err != nil {
		t.Fatal(err)
	}
	if !IsExecutableFile(f) {
		t.Fatalf("executable file reported as non-executable")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestValidateHTTPSURLAndNoDowngradeClient(t *testing.T) {
	if err := ValidateHTTPSURL("https://example.com/file"); err != nil {
		t.Errorf("https rejected: %v", err)
	}
	if err := ValidateHTTPSURL("http://127.0.0.1:8080/file"); err != nil {
		t.Errorf("loopback http rejected: %v", err)
	}
	if err := ValidateHTTPSURL("http://example.com/file"); err == nil {
		t.Errorf("remote http should be rejected")
	}

	var customCalled atomic.Bool
	var forwardedAuth atomic.Value
	hc := NoDowngradeClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			h := make(http.Header)
			switch r.URL.String() {
			case "https://a.example/down":
				h.Set("Location", "http://a.example/plain")
				return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			case "https://a.example/cross":
				h.Set("Location", "https://b.example/final")
				return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			default:
				forwardedAuth.Store(r.Header.Get("Authorization"))
				return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(bytes.NewBufferString("ok"))}, nil
			}
		}),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			customCalled.Store(true)
			return nil
		},
	})

	reqDown, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://a.example/down", nil)
	if resp, err := hc.Do(reqDown); err == nil {
		resp.Body.Close()
		t.Fatalf("expected downgrade redirect to fail")
	}

	reqCross, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://a.example/cross", nil)
	reqCross.Header.Set("Authorization", "Bearer secret")
	resp, err := hc.Do(reqCross)
	if err != nil {
		t.Fatalf("cross-host redirect failed: %v", err)
	}
	resp.Body.Close()
	if !customCalled.Load() {
		t.Fatalf("caller CheckRedirect was not invoked")
	}
	if got, _ := forwardedAuth.Load().(string); got != "" {
		t.Fatalf("Authorization leaked across host: %q", got)
	}
}
