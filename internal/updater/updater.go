// Package updater checks, verifies, and installs signed dispatch releases.
package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	sigbundle "github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	sigtuf "github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

const (
	repository          = "iafelix/agent-dispatch"
	githubTokenHost     = "github.com"
	githubTokenCommand  = "gh"
	githubOIDCIssuer    = "https://token.actions.githubusercontent.com"
	maxBinarySize       = 100 << 20
	maxSignatureSize    = 2 << 20
	maxErrorBodySize    = 4 << 10
	updateHTTPTimeout   = 20 * time.Second
	updateCheckTimeout  = 30 * time.Second
	githubAPIVersion    = "2022-11-28"
	updateUserAgent     = "agent-dispatch"
	releaseVersionRegex = `^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`
)

var (
	githubAPIBaseURL    = "https://api.github.com"
	osExecutable        = os.Executable
	newSigstoreVerifier = verify.NewVerifier
	newReleaseIdentity  = verify.NewShortCertificateIdentity
	verifyBundle        = func(verifier *verify.Verifier, signature *sigbundle.Bundle, policy verify.PolicyBuilder) error {
		_, err := verifier.Verify(signature, policy)
		return err
	}
	releaseVersionPattern = regexp.MustCompile(releaseVersionRegex)
	currentVersionPattern = regexp.MustCompile(strings.TrimSuffix(releaseVersionRegex, "$") + `(\+source\.[0-9a-f]{7,64})?$`)
)

type config struct {
	currentVersion string
	executablePath string
	apiBaseURL     string
	httpClient     *http.Client
	token          string
	goos           string
	goarch         string
	verify         func(context.Context, []byte, []byte, string) error
}

type release struct {
	TagName string  `json:"tag_name"`
	Assets  []asset `json:"assets"`
}

type asset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// CheckAndUpdate installs the latest signed release when it is newer than the running build.
func CheckAndUpdate(ctx context.Context, currentVersion string) (string, bool, error) {
	if currentVersion == "dev" {
		return "", false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	token, err := githubToken(ctx)
	if err != nil {
		return "", false, err
	}
	executablePath, err := osExecutable()
	if err != nil {
		return "", false, fmt.Errorf("locate current executable: %w", err)
	}
	return checkAndUpdate(ctx, config{
		currentVersion: currentVersion,
		executablePath: executablePath,
		apiBaseURL:     githubAPIBaseURL,
		httpClient:     &http.Client{Timeout: updateHTTPTimeout},
		token:          token,
		goos:           runtime.GOOS,
		goarch:         runtime.GOARCH,
		verify:         verifySignedBinary,
	})
}

func checkAndUpdate(ctx context.Context, cfg config) (string, bool, error) {
	if cfg.token == "" {
		return "", false, errors.New("GitHub token is unavailable")
	}
	if !currentVersionPattern.MatchString(cfg.currentVersion) {
		return "", false, fmt.Errorf("invalid current release version %q", cfg.currentVersion)
	}
	// A source snapshot may take a newer release, never its own baseline or an older one.
	cfg.currentVersion = strings.SplitN(cfg.currentVersion, "+", 2)[0]
	if cfg.apiBaseURL == "" {
		cfg.apiBaseURL = githubAPIBaseURL
	}
	if cfg.httpClient == nil {
		cfg.httpClient = &http.Client{Timeout: updateHTTPTimeout}
	}
	if cfg.goos == "" {
		cfg.goos = runtime.GOOS
	}
	if cfg.goarch == "" {
		cfg.goarch = runtime.GOARCH
	}
	if cfg.verify == nil {
		cfg.verify = verifySignedBinary
	}

	latest, err := getLatestRelease(ctx, cfg)
	if err != nil {
		return "", false, err
	}
	if !releaseVersionPattern.MatchString(latest.TagName) {
		return "", false, fmt.Errorf("invalid release version %q", latest.TagName)
	}
	comparison, err := compareVersions(latest.TagName, cfg.currentVersion)
	if err != nil {
		return "", false, err
	}
	if comparison <= 0 {
		return "", false, nil
	}

	binaryName := fmt.Sprintf("dispatch-%s-%s", cfg.goos, cfg.goarch)
	binaryAsset, err := findAsset(latest.Assets, binaryName)
	if err != nil {
		return "", false, err
	}
	signatureAsset, err := findAsset(latest.Assets, binaryName+".sigstore.json")
	if err != nil {
		return "", false, err
	}
	binary, err := downloadAsset(ctx, cfg, binaryAsset, maxBinarySize)
	if err != nil {
		return "", false, fmt.Errorf("download release binary: %w", err)
	}
	if len(binary) == 0 {
		return "", false, errors.New("release binary is empty")
	}
	signature, err := downloadAsset(ctx, cfg, signatureAsset, maxSignatureSize)
	if err != nil {
		return "", false, fmt.Errorf("download release signature: %w", err)
	}
	if err := cfg.verify(ctx, binary, signature, latest.TagName); err != nil {
		return "", false, fmt.Errorf("verify release signature: %w", err)
	}
	if err := replaceExecutable(cfg.executablePath, binary); err != nil {
		return "", false, fmt.Errorf("install release %s: %w", latest.TagName, err)
	}
	return latest.TagName, true, nil
}

func githubToken(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, githubTokenCommand, "auth", "token", "--hostname", githubTokenHost)
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("read GitHub CLI credentials: %w", err)
	}
	token := strings.TrimSpace(string(output))
	if token == "" {
		return "", errors.New("GitHub token is unavailable")
	}
	return token, nil
}

func getLatestRelease(ctx context.Context, cfg config) (release, error) {
	endpoint := strings.TrimRight(cfg.apiBaseURL, "/") + "/repos/" + repository + "/releases/latest"
	req, err := newGitHubRequest(ctx, http.MethodGet, endpoint, cfg.token)
	if err != nil {
		return release{}, err
	}
	resp, err := cfg.httpClient.Do(req)
	if err != nil {
		return release{}, fmt.Errorf("check latest GitHub release: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		err := githubResponseError("check latest GitHub release", resp)
		if closeErr := resp.Body.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close GitHub response: %w", closeErr))
		}
		return release{}, err
	}
	var result release
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, maxErrorBodySize*4)).Decode(&result)
	closeErr := resp.Body.Close()
	if decodeErr != nil {
		err := fmt.Errorf("decode latest GitHub release: %w", decodeErr)
		if closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close GitHub response: %w", closeErr))
		}
		return release{}, err
	}
	if closeErr != nil {
		return release{}, fmt.Errorf("close GitHub response: %w", closeErr)
	}
	if result.TagName == "" {
		return release{}, errors.New("latest GitHub release has no tag")
	}
	return result, nil
}

func findAsset(assets []asset, name string) (asset, error) {
	for _, candidate := range assets {
		if candidate.Name == name && candidate.URL != "" {
			return candidate, nil
		}
	}
	return asset{}, fmt.Errorf("release asset %q is missing", name)
}

func downloadAsset(ctx context.Context, cfg config, item asset, maxSize int64) ([]byte, error) {
	base, err := url.Parse(cfg.apiBaseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid GitHub API URL: %w", err)
	}
	req, err := newGitHubRequest(ctx, http.MethodGet, item.URL, cfg.token)
	if err != nil {
		return nil, err
	}
	if req.URL.Host != base.Host || req.URL.Scheme != base.Scheme {
		return nil, fmt.Errorf("asset URL %q is outside the GitHub API host", item.URL)
	}
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := cfg.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request release asset: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		err := githubResponseError("download release asset", resp)
		if closeErr := resp.Body.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close GitHub response: %w", closeErr))
		}
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	closeErr := resp.Body.Close()
	if err != nil {
		readErr := fmt.Errorf("read release asset: %w", err)
		if closeErr != nil {
			readErr = errors.Join(readErr, fmt.Errorf("close GitHub response: %w", closeErr))
		}
		return nil, readErr
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close GitHub response: %w", closeErr)
	}
	if int64(len(data)) > maxSize {
		return nil, fmt.Errorf("release asset exceeds %d bytes", maxSize)
	}
	return data, nil
}

func newGitHubRequest(ctx context.Context, method, endpoint, token string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create GitHub request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", updateUserAgent)
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	return req, nil
}

func githubResponseError(action string, resp *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodySize))
	if err != nil {
		return fmt.Errorf("%s: GitHub returned HTTP %d (could not read response body: %w)", action, resp.StatusCode, err)
	}
	if len(body) == 0 {
		return fmt.Errorf("%s: GitHub returned HTTP %d", action, resp.StatusCode)
	}
	return fmt.Errorf("%s: GitHub returned HTTP %d: %s", action, resp.StatusCode, strings.TrimSpace(string(body)))
}

func compareVersions(left, right string) (int, error) {
	leftParts, err := parseVersion(left)
	if err != nil {
		return 0, err
	}
	rightParts, err := parseVersion(right)
	if err != nil {
		return 0, err
	}
	for i := range leftParts {
		if leftParts[i] < rightParts[i] {
			return -1, nil
		}
		if leftParts[i] > rightParts[i] {
			return 1, nil
		}
	}
	return 0, nil
}

func parseVersion(value string) ([3]uint64, error) {
	matches := releaseVersionPattern.FindStringSubmatch(value)
	var result [3]uint64
	for i := range result {
		part, err := strconv.ParseUint(matches[i+1], 10, 64)
		if err != nil {
			return [3]uint64{}, fmt.Errorf("invalid release version %q: %w", value, err)
		}
		result[i] = part
	}
	return result, nil
}

func replaceExecutable(executablePath string, binary []byte) error {
	return replaceExecutableWithFileSystem(osUpdateFileSystem{}, executablePath, binary)
}

type updateFile interface {
	Name() string
	Write([]byte) (int, error)
	Chmod(os.FileMode) error
	Sync() error
	Close() error
}

type updateFileSystem interface {
	EvalSymlinks(string) (string, error)
	Stat(string) (os.FileInfo, error)
	CreateTemp(string, string) (updateFile, error)
	Remove(string) error
	Rename(string, string) error
}

type osUpdateFileSystem struct{}

func (osUpdateFileSystem) EvalSymlinks(path string) (string, error) {
	return filepath.EvalSymlinks(path)
}

func (osUpdateFileSystem) Stat(path string) (os.FileInfo, error) {
	return os.Stat(path)
}

func (osUpdateFileSystem) CreateTemp(dir, pattern string) (updateFile, error) {
	return os.CreateTemp(dir, pattern)
}

func (osUpdateFileSystem) Remove(path string) error {
	return os.Remove(path)
}

func (osUpdateFileSystem) Rename(oldPath, newPath string) error {
	return os.Rename(oldPath, newPath)
}

func replaceExecutableWithFileSystem(files updateFileSystem, executablePath string, binary []byte) (resultErr error) {
	if executablePath == "" {
		return errors.New("current executable path is empty")
	}
	resolvedPath, err := files.EvalSymlinks(executablePath)
	if err != nil {
		return fmt.Errorf("resolve current executable: %w", err)
	}
	info, err := files.Stat(resolvedPath)
	if err != nil {
		return fmt.Errorf("inspect current executable: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("current executable is not a regular file")
	}
	temp, err := files.CreateTemp(filepath.Dir(resolvedPath), ".dispatch-update-*")
	if err != nil {
		return fmt.Errorf("create update file: %w", err)
	}
	tempPath := temp.Name()
	defer func() {
		if err := files.Remove(tempPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			resultErr = errors.Join(resultErr, fmt.Errorf("remove update file: %w", err))
		}
	}()
	if _, err := temp.Write(binary); err != nil {
		return fmt.Errorf("write update file: %w", errors.Join(err, temp.Close()))
	}
	if err := temp.Chmod(info.Mode().Perm() | 0o111); err != nil {
		return fmt.Errorf("set update permissions: %w", errors.Join(err, temp.Close()))
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("sync update file: %w", errors.Join(err, temp.Close()))
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close update file: %w", err)
	}
	if err := files.Rename(tempPath, resolvedPath); err != nil {
		return fmt.Errorf("replace current executable: %w", err)
	}
	return nil
}

func verifySignedBinary(ctx context.Context, binaryData, signatureData []byte, tag string) error {
	options := sigtuf.DefaultOptions().WithContext(ctx)
	return verifySignedBinaryWithOptions(ctx, binaryData, signatureData, tag, options)
}

func verifySignedBinaryWithOptions(ctx context.Context, binaryData, signatureData []byte, tag string, options *sigtuf.Options) error {
	var signature sigbundle.Bundle
	if err := signature.UnmarshalJSON(signatureData); err != nil {
		return fmt.Errorf("decode Sigstore bundle: %w", err)
	}
	tufClient, err := sigtuf.New(options.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("initialize Sigstore trusted root: %w", err)
	}
	trustedRootData, err := tufClient.GetTarget("trusted_root.json")
	if err != nil {
		return fmt.Errorf("load Sigstore trusted root: %w", err)
	}
	trustedRoot, err := root.NewTrustedRootFromJSON(trustedRootData)
	if err != nil {
		return fmt.Errorf("parse Sigstore trusted root: %w", err)
	}
	verifier, err := newSigstoreVerifier(
		root.TrustedMaterialCollection{trustedRoot},
		verify.WithSignedCertificateTimestamps(1),
		verify.WithObserverTimestamps(1),
		verify.WithTransparencyLog(1),
	)
	if err != nil {
		return fmt.Errorf("initialize Sigstore verifier: %w", err)
	}
	identity := "https://github.com/" + repository + "/.github/workflows/release.yml@refs/tags/" + tag
	certificateIdentity, err := newReleaseIdentity(githubOIDCIssuer, "", identity, "")
	if err != nil {
		return fmt.Errorf("configure release identity: %w", err)
	}
	err = verifyBundle(
		verifier,
		&signature,
		verify.NewPolicy(
			verify.WithArtifact(bytes.NewReader(binaryData)),
			verify.WithCertificateIdentity(certificateIdentity),
		),
	)
	if err != nil {
		return fmt.Errorf("sigstore verification failed: %w", err)
	}
	return nil
}
