package updater

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	sigbundle "github.com/sigstore/sigstore-go/pkg/bundle"
	sigroot "github.com/sigstore/sigstore-go/pkg/root"
	sigstoredata "github.com/sigstore/sigstore-go/pkg/testing/data"
	sigtuf "github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"
	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

func TestCheckAndUpdateInstallsVerifiedLatestRelease(t *testing.T) {
	binary := []byte("verified binary")
	signature := []byte(`{"signature":"bundle"}`)
	var verifiedTag string
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/repos/iafelix/agent-dispatch/releases/latest":
			fmt.Fprint(w, `{"tag_name":"v1.2.0","assets":[{"name":"dispatch-`+runtime.GOOS+`-`+runtime.GOARCH+`","url":"`+serverURL(r)+`/assets/binary"},{"name":"dispatch-`+runtime.GOOS+`-`+runtime.GOARCH+`.sigstore.json","url":"`+serverURL(r)+`/assets/signature"}]}`)
		case "/assets/binary":
			_, _ = w.Write(binary)
		case "/assets/signature":
			_, _ = w.Write(signature)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "dispatch")
	if err := os.WriteFile(path, []byte("old binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	result, updated, err := checkAndUpdate(context.Background(), config{
		currentVersion: "v1.0.0",
		executablePath: path,
		apiBaseURL:     server.URL,
		httpClient:     server.Client(),
		token:          "test-token",
		verify: func(_ context.Context, gotBinary, gotSignature []byte, tag string) error {
			if string(gotBinary) != string(binary) || string(gotSignature) != string(signature) {
				t.Fatalf("verified unexpected artifact: binary=%q signature=%q", gotBinary, gotSignature)
			}
			verifiedTag = tag
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated || result != "v1.2.0" {
		t.Fatalf("result = %q, updated = %v", result, updated)
	}
	if verifiedTag != "v1.2.0" {
		t.Fatalf("verified tag = %q", verifiedTag)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(binary) {
		t.Fatalf("installed binary = %q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed binary is not executable: mode %v", info.Mode().Perm())
	}
	if strings.Join(requests, ",") != "/repos/iafelix/agent-dispatch/releases/latest,/assets/binary,/assets/signature" {
		t.Fatalf("requests = %v", requests)
	}
}

func TestCheckAndUpdateLeavesCurrentBinaryWhenVerificationFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dispatch")
	if err := os.WriteFile(path, []byte("old binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	server := releaseServer(t, "v1.2.0", []byte("malicious binary"), []byte("invalid bundle"))
	defer server.Close()

	_, updated, err := checkAndUpdate(context.Background(), config{
		currentVersion: "v1.0.0",
		executablePath: path,
		apiBaseURL:     server.URL,
		httpClient:     server.Client(),
		token:          "test-token",
		verify: func(context.Context, []byte, []byte, string) error {
			return errors.New("signature rejected")
		},
	})
	if err == nil || !strings.Contains(err.Error(), "signature rejected") {
		t.Fatalf("err = %v", err)
	}
	if updated {
		t.Fatal("an unverified update must not be installed")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "old binary" {
		t.Fatalf("current binary changed to %q", got)
	}
}

func TestCheckAndUpdateDoesNotDownloadWhenAlreadyCurrent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/iafelix/agent-dispatch/releases/latest" {
			t.Errorf("unexpected request %q", r.URL.Path)
		}
		fmt.Fprint(w, `{"tag_name":"v1.2.0"}`)
	}))
	defer server.Close()

	result, updated, err := checkAndUpdate(context.Background(), config{
		currentVersion: "v1.2.0",
		apiBaseURL:     server.URL,
		httpClient:     server.Client(),
		token:          "test-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result != "" || updated {
		t.Fatalf("result = %q, updated = %v", result, updated)
	}
}

func TestSourceBuildUpdatesOnlyPastItsReleaseBaseline(t *testing.T) {
	for _, tt := range []struct {
		current string
		latest  string
		update  bool
	}{
		{"v0.0.0+source.abcdef123456", "v0.1.0", true},
		{"v1.2.0+source.abcdef123456", "v1.3.0", true},
		{"v1.2.0+source.abcdef123456", "v1.2.0", false},
		{"v1.2.0+source.abcdef123456", "v1.1.0", false},
	} {
		t.Run(tt.current+"/"+tt.latest, func(t *testing.T) {
			server := releaseServer(t, tt.latest, []byte("signed release"), []byte("bundle"))
			defer server.Close()
			path := filepath.Join(t.TempDir(), "dispatch")
			if err := os.WriteFile(path, []byte("source build"), 0o700); err != nil {
				t.Fatal(err)
			}
			verified := false
			_, updated, err := checkAndUpdate(context.Background(), config{
				currentVersion: tt.current,
				executablePath: path,
				apiBaseURL:     server.URL,
				httpClient:     server.Client(),
				token:          "test-token",
				verify: func(_ context.Context, _, _ []byte, tag string) error {
					verified = true
					if tag != tt.latest {
						t.Errorf("verified tag = %q, want %q", tag, tt.latest)
					}
					return nil
				},
			})
			if err != nil || updated != tt.update || verified != tt.update {
				t.Fatalf("updated=%v verified=%v err=%v, want update=%v", updated, verified, err, tt.update)
			}
			binary, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := "source build"
			if tt.update {
				want = "signed release"
			}
			if string(binary) != want {
				t.Fatalf("binary = %q, want %q", binary, want)
			}
		})
	}
}

func TestCheckAndUpdateRejectsInvalidReleaseVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"nightly"}`)
	}))
	defer server.Close()

	_, _, err := checkAndUpdate(context.Background(), config{
		currentVersion: "v1.2.0",
		apiBaseURL:     server.URL,
		httpClient:     server.Client(),
		token:          "test-token",
	})
	if err == nil || !strings.Contains(err.Error(), "invalid release version") {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckAndUpdateFailsWhenReleaseHasNoPlatformAsset(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v1.2.0","assets":[]}`)
	}))
	defer server.Close()

	_, _, err := checkAndUpdate(context.Background(), config{
		currentVersion: "v1.0.0",
		apiBaseURL:     server.URL,
		httpClient:     server.Client(),
		token:          "test-token",
	})
	if err == nil || !strings.Contains(err.Error(), "release asset") {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckAndUpdateRequiresAuthentication(t *testing.T) {
	_, _, err := checkAndUpdate(context.Background(), config{})
	if err == nil || !strings.Contains(err.Error(), "GitHub token") {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckAndUpdateRejectsExternalAssetURLs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v1.2.0","assets":[{"name":"dispatch-`+runtime.GOOS+`-`+runtime.GOARCH+`","url":"https://attacker.example/binary"},{"name":"dispatch-`+runtime.GOOS+`-`+runtime.GOARCH+`.sigstore.json","url":"https://attacker.example/signature"}]}`)
	}))
	defer server.Close()

	_, updated, err := checkAndUpdate(context.Background(), config{
		currentVersion: "v1.0.0",
		apiBaseURL:     server.URL,
		httpClient:     server.Client(),
		token:          "test-token",
	})
	if err == nil || !strings.Contains(err.Error(), "outside the GitHub API host") {
		t.Fatalf("err = %v", err)
	}
	if updated {
		t.Fatal("an external asset must not be installed")
	}
}

func TestCheckAndUpdateSkipsDevelopmentBuild(t *testing.T) {
	result, updated, err := CheckAndUpdate(context.Background(), "dev")
	if err != nil {
		t.Fatal(err)
	}
	if result != "" || updated {
		t.Fatalf("result = %q, updated = %v", result, updated)
	}
}

func TestCheckAndUpdateUsesCLIAuthAndConfiguredAPI(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "gh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'test-token\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/iafelix/agent-dispatch/releases/latest" {
			t.Errorf("request path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		fmt.Fprint(w, `{"tag_name":"v1.0.0"}`)
	}))
	defer server.Close()
	oldAPIURL, oldExecutable := githubAPIBaseURL, osExecutable
	githubAPIBaseURL = server.URL
	t.Cleanup(func() {
		githubAPIBaseURL, osExecutable = oldAPIURL, oldExecutable
	})

	result, updated, err := CheckAndUpdate(context.Background(), "v1.0.0")
	if err != nil || updated || result != "" {
		t.Fatalf("result = %q, updated = %v, err = %v", result, updated, err)
	}

	osExecutable = func() (string, error) { return "", errors.New("injected lookup failure") }
	if _, _, err := CheckAndUpdate(context.Background(), "v1.0.0"); err == nil || !strings.Contains(err.Error(), "locate current executable") {
		t.Fatalf("error for executable lookup failure = %v", err)
	}

	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	osExecutable = oldExecutable
	if _, _, err := CheckAndUpdate(context.Background(), "v1.0.0"); err == nil || !strings.Contains(err.Error(), "read GitHub CLI credentials") {
		t.Fatalf("error for CLI authentication failure = %v", err)
	}
}

func TestCheckAndUpdateAppliesDefaultConfig(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v1.0.0"}`)
	}))
	defer server.Close()
	oldAPIURL := githubAPIBaseURL
	githubAPIBaseURL = server.URL
	t.Cleanup(func() { githubAPIBaseURL = oldAPIURL })

	_, updated, err := checkAndUpdate(context.Background(), config{
		currentVersion: "v1.0.0",
		token:          "test-token",
	})
	if err != nil || updated {
		t.Fatalf("updated = %v, err = %v", updated, err)
	}
}

func TestCheckAndUpdateReportsReleaseFailures(t *testing.T) {
	tests := []struct {
		name        string
		current     string
		releaseJSON string
		assetPaths  map[string][]byte
		executable  string
		verify      func(context.Context, []byte, []byte, string) error
		wantErr     string
	}{
		{name: "invalid current version", current: "dev", wantErr: "invalid current release version"},
		{name: "invalid source version", current: "v1.0.0+source.not-a-commit", wantErr: "invalid current release version"},
		{name: "latest release request", current: "v1.0.0", wantErr: "check latest GitHub release"},
		{name: "invalid release version", current: "v1.0.0", releaseJSON: `{"tag_name":"nightly"}`, wantErr: "invalid release version"},
		{name: "source snapshot is not a release", current: "v1.0.0+source.abcdef123456", releaseJSON: `{"tag_name":"v1.1.0+source.abcdef123456"}`, wantErr: "invalid release version"},
		{name: "version overflow", current: "v1.0.0", releaseJSON: `{"tag_name":"v18446744073709551616.0.0"}`, wantErr: "invalid release version"},
		{name: "binary missing", current: "v1.0.0", releaseJSON: `{"tag_name":"v1.1.0","assets":[{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `.sigstore.json","url":"https://api.github.test/signature"}]}`, wantErr: "release asset"},
		{name: "signature missing", current: "v1.0.0", releaseJSON: `{"tag_name":"v1.1.0","assets":[{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `","url":"https://api.github.test/binary"}]}`, wantErr: "release asset"},
		{name: "binary download", current: "v1.0.0", releaseJSON: `{"tag_name":"v1.1.0","assets":[{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `","url":"https://api.github.test/missing"},{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `.sigstore.json","url":"https://api.github.test/signature"}]}`, wantErr: "download release binary"},
		{name: "empty binary", current: "v1.0.0", releaseJSON: `{"tag_name":"v1.1.0","assets":[{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `","url":"https://api.github.test/binary"},{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `.sigstore.json","url":"https://api.github.test/signature"}]}`, assetPaths: map[string][]byte{"/binary": {}}, wantErr: "release binary is empty"},
		{name: "signature download", current: "v1.0.0", releaseJSON: `{"tag_name":"v1.1.0","assets":[{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `","url":"https://api.github.test/binary"},{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `.sigstore.json","url":"https://api.github.test/missing"}]}`, assetPaths: map[string][]byte{"/binary": []byte("binary")}, wantErr: "download release signature"},
		{name: "install", current: "v1.0.0", releaseJSON: `{"tag_name":"v1.1.0","assets":[{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `","url":"https://api.github.test/binary"},{"name":"dispatch-` + runtime.GOOS + `-` + runtime.GOARCH + `.sigstore.json","url":"https://api.github.test/signature"}]}`, assetPaths: map[string][]byte{"/binary": []byte("binary"), "/signature": []byte("sig")}, verify: func(context.Context, []byte, []byte, string) error { return nil }, wantErr: "current executable path is empty"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/repos/iafelix/agent-dispatch/releases/latest" {
					if test.name == "latest release request" {
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
						return
					}
					fmt.Fprint(w, strings.ReplaceAll(test.releaseJSON, "https://api.github.test", server.URL))
					return
				}
				if data, ok := test.assetPaths[r.URL.Path]; ok {
					_, _ = w.Write(data)
					return
				}
				http.NotFound(w, r)
			}))
			defer server.Close()
			current := test.current
			if current == "" {
				current = "v1.0.0"
			}
			_, _, err := checkAndUpdate(context.Background(), config{
				currentVersion: current,
				executablePath: test.executable,
				apiBaseURL:     server.URL,
				httpClient:     server.Client(),
				token:          "test-token",
				verify:         test.verify,
			})
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("error = %v, want substring %q", err, test.wantErr)
			}
		})
	}

	if _, _, err := checkAndUpdate(context.Background(), config{currentVersion: "v1.0.0", apiBaseURL: "://invalid", token: "token"}); err == nil {
		t.Fatal("expected release request construction to fail")
	}
}

func TestGitHubTokenReadsAndValidatesCLIOutput(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "gh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf ' test-token \\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	token, err := githubToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if token != "test-token" {
		t.Fatalf("token = %q", token)
	}

	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := githubToken(context.Background()); err == nil || !strings.Contains(err.Error(), "read GitHub CLI credentials") {
		t.Fatalf("error for failed gh command = %v", err)
	}

	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf ' \\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := githubToken(context.Background()); err == nil || !strings.Contains(err.Error(), "GitHub token is unavailable") {
		t.Fatalf("error for empty token = %v", err)
	}
}

func TestVerifySignedBinaryRejectsMalformedBundle(t *testing.T) {
	err := verifySignedBinary(context.Background(), []byte("binary"), []byte("{"), "v1.2.0")
	if err == nil || !strings.Contains(err.Error(), "decode Sigstore bundle") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifySignedBinaryWithOptionsRejectsInvalidTUFRoot(t *testing.T) {
	options := sigtuf.DefaultOptions().
		WithRoot([]byte("invalid root")).
		WithCachePath(t.TempDir()).
		WithDisableLocalCache()
	err := verifySignedBinaryWithOptions(context.Background(), []byte("binary"), testSigstoreBundle(t), "v1.2.0", options)
	if err == nil || !strings.Contains(err.Error(), "initialize Sigstore trusted root") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifySignedBinaryWithOptionsReportsMissingTrustedRootTarget(t *testing.T) {
	options := localTUFOptions(t, nil)
	err := verifySignedBinaryWithOptions(context.Background(), []byte("binary"), testSigstoreBundle(t), "v1.2.0", options)
	if err == nil || !strings.Contains(err.Error(), "load Sigstore trusted root") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifySignedBinaryWithOptionsRejectsMalformedTrustedRoot(t *testing.T) {
	options := localTUFOptions(t, []byte("invalid trusted root"))
	err := verifySignedBinaryWithOptions(context.Background(), []byte("binary"), testSigstoreBundle(t), "v1.2.0", options)
	if err == nil || !strings.Contains(err.Error(), "parse Sigstore trusted root") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifySignedBinaryWithOptionsValidatesReleaseBundle(t *testing.T) {
	trustedRoot, err := json.Marshal(sigstoredata.TrustedRoot(t, "public-good.json"))
	if err != nil {
		t.Fatal(err)
	}
	options := localTUFOptions(t, trustedRoot)
	bundle := testSigstoreBundle(t)
	err = verifySignedBinaryWithOptions(context.Background(), []byte("not the signed artifact"), bundle, "v1.2.0", options)
	if err == nil || !strings.Contains(err.Error(), "sigstore verification failed") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifySignedBinaryWithOptionsRejectsUnusableTrustedRoot(t *testing.T) {
	options := localTUFOptions(t, []byte(`{"mediaType":"application/vnd.dev.sigstore.trustedroot+json;version=0.1"}`))
	err := verifySignedBinaryWithOptions(context.Background(), []byte("binary"), testSigstoreBundle(t), "v1.2.0", options)
	if err == nil {
		t.Fatal("expected invalid trusted material error")
	}
}

func testSigstoreBundle(t *testing.T) []byte {
	t.Helper()
	bundle, err := json.Marshal(sigstoredata.Bundle(t, "sigstore.js@2.0.0-provenance.sigstore.json"))
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type failingReadCloser struct{}

func (failingReadCloser) Read([]byte) (int, error) { return 0, errors.New("injected read failure") }
func (failingReadCloser) Close() error             { return errors.New("injected close failure") }

type closeFailReadCloser struct {
	reader *strings.Reader
}

func (r closeFailReadCloser) Read(p []byte) (int, error) { return r.reader.Read(p) }
func (closeFailReadCloser) Close() error                 { return errors.New("injected close failure") }

type closeFailAfterReadCloser struct {
	reader *strings.Reader
}

func (r closeFailAfterReadCloser) Read(p []byte) (int, error) { return r.reader.Read(p) }
func (closeFailAfterReadCloser) Close() error                 { return errors.New("injected close failure") }

func TestLatestReleaseReportsRequestAndResponseFailures(t *testing.T) {
	cfg := config{apiBaseURL: "://invalid", token: "token"}
	if _, err := getLatestRelease(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "create GitHub request") {
		t.Fatalf("error for invalid endpoint = %v", err)
	}

	cfg.apiBaseURL = "https://api.github.test"
	cfg.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("injected transport failure")
	})}
	if _, err := getLatestRelease(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "check latest GitHub release") {
		t.Fatalf("error for request failure = %v", err)
	}

	for _, test := range []struct {
		name    string
		status  int
		body    io.ReadCloser
		wantErr string
	}{
		{name: "response body", status: http.StatusForbidden, body: io.NopCloser(strings.NewReader("denied")), wantErr: "HTTP 403: denied"},
		{name: "empty response", status: http.StatusNotFound, body: io.NopCloser(strings.NewReader("")), wantErr: "HTTP 404"},
		{name: "read response error", status: http.StatusUnauthorized, body: failingReadCloser{}, wantErr: "could not read response body"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: test.status, Body: test.body}, nil
			})}
			if _, err := getLatestRelease(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("error = %v, want substring %q", err, test.wantErr)
			}
		})
	}

	for _, body := range []string{"{", `{"assets":[]}`} {
		cfg.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		if _, err := getLatestRelease(context.Background(), cfg); err == nil {
			t.Fatalf("expected malformed/empty-tag response to fail: %q", body)
		}
	}

	for _, test := range []struct {
		body    string
		wantErr string
	}{
		{body: "{", wantErr: "decode latest GitHub release"},
		{body: `{"tag_name":"v1.0.0"}`, wantErr: "close GitHub response"},
	} {
		cfg.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       closeFailReadCloser{reader: strings.NewReader(test.body)},
			}, nil
		})}
		if _, err := getLatestRelease(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), test.wantErr) {
			t.Fatalf("error = %v, want substring %q", err, test.wantErr)
		}
	}
}

func TestDownloadAssetReportsInvalidURLAndTransportFailures(t *testing.T) {
	cfg := config{apiBaseURL: "://invalid", token: "token"}
	if _, err := downloadAsset(context.Background(), cfg, asset{URL: "https://api.github.test/file"}, 10); err == nil || !strings.Contains(err.Error(), "invalid GitHub API URL") {
		t.Fatalf("error for invalid API URL = %v", err)
	}
	cfg.apiBaseURL = "https://api.github.test"
	if _, err := downloadAsset(context.Background(), cfg, asset{URL: "://invalid"}, 10); err == nil || !strings.Contains(err.Error(), "create GitHub request") {
		t.Fatalf("error for malformed request URL = %v", err)
	}
	cfg.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("injected transport failure")
	})}
	if _, err := downloadAsset(context.Background(), cfg, asset{URL: "https://api.github.test/file"}, 10); err == nil || !strings.Contains(err.Error(), "request release asset") {
		t.Fatalf("error for request failure = %v", err)
	}
}

func TestDownloadAssetReportsResponseFailures(t *testing.T) {
	cfg := config{apiBaseURL: "https://api.github.test", token: "token"}
	for _, test := range []struct {
		name    string
		status  int
		body    io.ReadCloser
		limit   int64
		wantErr string
	}{
		{name: "http status", status: http.StatusNotFound, body: io.NopCloser(strings.NewReader("missing")), limit: 10, wantErr: "HTTP 404: missing"},
		{name: "read and close", status: http.StatusOK, body: failingReadCloser{}, limit: 10, wantErr: "read release asset"},
		{name: "too large", status: http.StatusOK, body: io.NopCloser(strings.NewReader("larger")), limit: 2, wantErr: "exceeds 2 bytes"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: test.status, Body: test.body}, nil
			})}
			if _, err := downloadAsset(context.Background(), cfg, asset{URL: "https://api.github.test/file"}, test.limit); err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("error = %v, want substring %q", err, test.wantErr)
			}
		})
	}
	for _, test := range []struct {
		status  int
		body    io.ReadCloser
		wantErr string
	}{
		{status: http.StatusForbidden, body: closeFailAfterReadCloser{reader: strings.NewReader("denied")}, wantErr: "HTTP 403"},
		{status: http.StatusOK, body: closeFailAfterReadCloser{reader: strings.NewReader("ok")}, wantErr: "close GitHub response"},
	} {
		cfg.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: test.status, Body: test.body}, nil
		})}
		if _, err := downloadAsset(context.Background(), cfg, asset{URL: "https://api.github.test/file"}, 10); err == nil || !strings.Contains(err.Error(), test.wantErr) {
			t.Fatalf("error = %v, want substring %q", err, test.wantErr)
		}
	}
}

func TestNewGitHubRequestRejectsMalformedURL(t *testing.T) {
	if _, err := newGitHubRequest(context.Background(), http.MethodGet, "://bad", "token"); err == nil {
		t.Fatal("expected malformed URL error")
	}
}

func TestVersionComparisonAndParsingRejectOverflow(t *testing.T) {
	if comparison, err := compareVersions("v1.0.0", "v2.0.0"); err != nil || comparison >= 0 {
		t.Fatalf("comparison = %d, err = %v", comparison, err)
	}
	if _, err := compareVersions("v18446744073709551616.0.0", "v1.0.0"); err == nil {
		t.Fatal("expected oversized version component to fail")
	}
	if _, err := compareVersions("v1.0.0", "v18446744073709551616.0.0"); err == nil {
		t.Fatal("expected oversized current component to fail")
	}
	if _, err := parseVersion("v18446744073709551616.0.0"); err == nil {
		t.Fatal("expected version parsing overflow")
	}
}

func TestReplaceExecutableRejectsInvalidTargets(t *testing.T) {
	if err := replaceExecutable("", []byte("binary")); err == nil {
		t.Fatal("expected empty executable path to fail")
	}
	if err := replaceExecutable(filepath.Join(t.TempDir(), "missing"), []byte("binary")); err == nil || !strings.Contains(err.Error(), "resolve current executable") {
		t.Fatalf("error for missing path = %v", err)
	}
	if err := replaceExecutable(t.TempDir(), []byte("binary")); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("error for directory target = %v", err)
	}
}

type fakeUpdateFile struct {
	name     string
	writeErr error
	chmodErr error
	syncErr  error
	closeErr error
}

func (f *fakeUpdateFile) Name() string                { return f.name }
func (f *fakeUpdateFile) Write(p []byte) (int, error) { return len(p), f.writeErr }
func (f *fakeUpdateFile) Chmod(os.FileMode) error     { return f.chmodErr }
func (f *fakeUpdateFile) Sync() error                 { return f.syncErr }
func (f *fakeUpdateFile) Close() error                { return f.closeErr }

type fakeUpdateFileSystem struct {
	target    string
	statErr   error
	createErr error
	removeErr error
	renameErr error
	file      *fakeUpdateFile
}

func (f fakeUpdateFileSystem) EvalSymlinks(string) (string, error) { return f.target, nil }
func (f fakeUpdateFileSystem) Stat(path string) (os.FileInfo, error) {
	if f.statErr != nil {
		return nil, f.statErr
	}
	return os.Stat(path)
}
func (f fakeUpdateFileSystem) CreateTemp(string, string) (updateFile, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	return f.file, nil
}
func (f fakeUpdateFileSystem) Remove(string) error { return f.removeErr }
func (f fakeUpdateFileSystem) Rename(string, string) error {
	return f.renameErr
}

func TestReplaceExecutableReportsFilesystemFailures(t *testing.T) {
	target := filepath.Join(t.TempDir(), "dispatch")
	if err := os.WriteFile(target, []byte("current"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		fs   func(*fakeUpdateFile) fakeUpdateFileSystem
		want string
	}{
		{name: "stat", fs: func(*fakeUpdateFile) fakeUpdateFileSystem {
			return fakeUpdateFileSystem{target: target, statErr: errors.New("stat failed")}
		}, want: "inspect current executable"},
		{name: "create", fs: func(*fakeUpdateFile) fakeUpdateFileSystem {
			return fakeUpdateFileSystem{target: target, createErr: errors.New("create failed")}
		}, want: "create update file"},
		{name: "write", fs: func(file *fakeUpdateFile) fakeUpdateFileSystem {
			file.writeErr = errors.New("write failed")
			file.closeErr = errors.New("close failed")
			return fakeUpdateFileSystem{target: target, file: file}
		}, want: "write update file"},
		{name: "chmod", fs: func(file *fakeUpdateFile) fakeUpdateFileSystem {
			file.chmodErr = errors.New("chmod failed")
			return fakeUpdateFileSystem{target: target, file: file}
		}, want: "set update permissions"},
		{name: "sync", fs: func(file *fakeUpdateFile) fakeUpdateFileSystem {
			file.syncErr = errors.New("sync failed")
			return fakeUpdateFileSystem{target: target, file: file}
		}, want: "sync update file"},
		{name: "close", fs: func(file *fakeUpdateFile) fakeUpdateFileSystem {
			file.closeErr = errors.New("close failed")
			return fakeUpdateFileSystem{target: target, file: file}
		}, want: "close update file"},
		{name: "rename", fs: func(file *fakeUpdateFile) fakeUpdateFileSystem {
			return fakeUpdateFileSystem{target: target, file: file, renameErr: errors.New("rename failed")}
		}, want: "replace current executable"},
		{name: "cleanup", fs: func(file *fakeUpdateFile) fakeUpdateFileSystem {
			return fakeUpdateFileSystem{target: target, file: file, removeErr: errors.New("remove failed")}
		}, want: "remove update file"},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := &fakeUpdateFile{name: filepath.Join(filepath.Dir(target), ".update")}
			if err := replaceExecutableWithFileSystem(test.fs(file), target, []byte("new binary")); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want substring %q", err, test.want)
			}
		})
	}
}

func TestVerifySignedBinaryWithOptionsReportsVerifierSetupFailures(t *testing.T) {
	trustedRoot, err := json.Marshal(sigstoredata.TrustedRoot(t, "public-good.json"))
	if err != nil {
		t.Fatal(err)
	}
	options := localTUFOptions(t, trustedRoot)
	bundle := testSigstoreBundle(t)
	oldNewVerifier, oldNewIdentity, oldVerifyBundle := newSigstoreVerifier, newReleaseIdentity, verifyBundle
	t.Cleanup(func() {
		newSigstoreVerifier, newReleaseIdentity, verifyBundle = oldNewVerifier, oldNewIdentity, oldVerifyBundle
	})

	newSigstoreVerifier = func(sigroot.TrustedMaterial, ...verify.VerifierOption) (*verify.Verifier, error) {
		return nil, errors.New("injected verifier setup failure")
	}
	if err := verifySignedBinaryWithOptions(context.Background(), []byte("binary"), bundle, "v1.2.0", options); err == nil || !strings.Contains(err.Error(), "initialize Sigstore verifier") {
		t.Fatalf("verifier setup error = %v", err)
	}

	newSigstoreVerifier = oldNewVerifier
	newReleaseIdentity = func(string, string, string, string) (verify.CertificateIdentity, error) {
		return verify.CertificateIdentity{}, errors.New("injected identity failure")
	}
	if err := verifySignedBinaryWithOptions(context.Background(), []byte("binary"), bundle, "v1.2.0", options); err == nil || !strings.Contains(err.Error(), "configure release identity") {
		t.Fatalf("identity setup error = %v", err)
	}

	newReleaseIdentity = oldNewIdentity
	verifyBundle = func(*verify.Verifier, *sigbundle.Bundle, verify.PolicyBuilder) error { return nil }
	if err := verifySignedBinaryWithOptions(context.Background(), []byte("binary"), bundle, "v1.2.0", options); err != nil {
		t.Fatalf("valid verifier setup should complete: %v", err)
	}
}

func releaseServer(t *testing.T, tag string, binary, signature []byte) *httptest.Server {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/iafelix/agent-dispatch/releases/latest":
			_ = json.NewEncoder(w).Encode(release{
				TagName: tag,
				Assets: []asset{
					{Name: fmt.Sprintf("dispatch-%s-%s", runtime.GOOS, runtime.GOARCH), URL: server.URL + "/binary"},
					{Name: fmt.Sprintf("dispatch-%s-%s.sigstore.json", runtime.GOOS, runtime.GOARCH), URL: server.URL + "/signature"},
				},
			})
		case "/binary":
			_, _ = w.Write(binary)
		case "/signature":
			_, _ = w.Write(signature)
		default:
			http.NotFound(w, r)
		}
	}))
	return server
}

func serverURL(r *http.Request) string {
	return "http://" + r.Host
}

type localTUFRepository struct {
	root       []byte
	targets    []byte
	snapshot   []byte
	timestamp  []byte
	targetData []byte
}

func (r localTUFRepository) DownloadFile(rawURL string, _ int64, _ time.Duration) ([]byte, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	switch {
	case strings.HasSuffix(parsed.Path, "/timestamp.json"):
		return r.timestamp, nil
	case strings.HasSuffix(parsed.Path, "/1.snapshot.json"):
		return r.snapshot, nil
	case strings.HasSuffix(parsed.Path, "/1.targets.json"):
		return r.targets, nil
	case strings.HasSuffix(parsed.Path, "/1.root.json"):
		return r.root, nil
	case strings.Contains(parsed.Path, "/targets/") && strings.Contains(parsed.Path, "trusted_root.json"):
		return r.targetData, nil
	default:
		return nil, &metadata.ErrDownloadHTTP{StatusCode: http.StatusNotFound}
	}
}

func localTUFOptions(t *testing.T, targetData []byte) *sigtuf.Options {
	t.Helper()
	repositoryData, err := newLocalTUFRepository(t, targetData)
	if err != nil {
		t.Fatal(err)
	}
	return sigtuf.DefaultOptions().
		WithRepositoryBaseURL("https://tuf.example.test").
		WithRoot(repositoryData.root).
		WithCachePath(t.TempDir()).
		WithFetcher(repositoryData).
		WithDisableLocalCache()
}

func newLocalTUFRepository(t *testing.T, targetData []byte) (localTUFRepository, error) {
	t.Helper()
	expires := time.Now().Add(24 * time.Hour).UTC()
	rootMetadata := metadata.Root(expires)
	targetsMetadata := metadata.Targets(expires)
	snapshotMetadata := metadata.Snapshot(expires)
	timestampMetadata := metadata.Timestamp(expires)
	privateKeys := make(map[string]ed25519.PrivateKey)
	for _, role := range []string{metadata.ROOT, metadata.TARGETS, metadata.SNAPSHOT, metadata.TIMESTAMP} {
		publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return localTUFRepository{}, err
		}
		key, err := metadata.KeyFromPublicKey(publicKey)
		if err != nil {
			return localTUFRepository{}, err
		}
		if err := rootMetadata.Signed.AddKey(key, role); err != nil {
			return localTUFRepository{}, err
		}
		privateKeys[role] = privateKey
	}
	if targetData != nil {
		targetPath := filepath.Join(t.TempDir(), "trusted_root.json")
		if err := os.WriteFile(targetPath, targetData, 0o600); err != nil {
			return localTUFRepository{}, err
		}
		targetFile, err := metadata.TargetFile().FromFile(targetPath, "sha256")
		if err != nil {
			return localTUFRepository{}, err
		}
		targetsMetadata.Signed.Targets["trusted_root.json"] = targetFile
	}
	snapshotMetadata.Signed.Meta["targets.json"] = metadata.MetaFile(targetsMetadata.Signed.Version)
	timestampMetadata.Signed.Meta["snapshot.json"] = metadata.MetaFile(snapshotMetadata.Signed.Version)
	for _, role := range []string{metadata.ROOT, metadata.TARGETS, metadata.SNAPSHOT, metadata.TIMESTAMP} {
		signer, err := signature.LoadSigner(privateKeys[role], crypto.Hash(0))
		if err != nil {
			return localTUFRepository{}, err
		}
		switch role {
		case metadata.ROOT:
			_, err = rootMetadata.Sign(signer)
		case metadata.TARGETS:
			_, err = targetsMetadata.Sign(signer)
		case metadata.SNAPSHOT:
			_, err = snapshotMetadata.Sign(signer)
		case metadata.TIMESTAMP:
			_, err = timestampMetadata.Sign(signer)
		}
		if err != nil {
			return localTUFRepository{}, err
		}
	}
	rootData, err := rootMetadata.ToBytes(false)
	if err != nil {
		return localTUFRepository{}, err
	}
	targetsData, err := targetsMetadata.ToBytes(false)
	if err != nil {
		return localTUFRepository{}, err
	}
	snapshotData, err := snapshotMetadata.ToBytes(false)
	if err != nil {
		return localTUFRepository{}, err
	}
	timestampData, err := timestampMetadata.ToBytes(false)
	if err != nil {
		return localTUFRepository{}, err
	}
	return localTUFRepository{
		root:       rootData,
		targets:    targetsData,
		snapshot:   snapshotData,
		timestamp:  timestampData,
		targetData: targetData,
	}, nil
}
