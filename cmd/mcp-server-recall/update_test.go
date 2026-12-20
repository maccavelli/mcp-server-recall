package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/maccavelli/go-selfupdate-lib/buildinfo"
	"github.com/maccavelli/go-selfupdate-lib/selfupdate"
	"github.com/maccavelli/go-selfupdate-lib/selfupdate/cli"
)

// stubUpdateCLI records the call cli.Command receives and returns a canned
// exit code, so wiring can be tested without the network or a real updater.
type stubCall struct {
	args    []string
	product string
	id      buildinfo.Info
	handler func() (*selfupdate.Updater, error)
	opts    cli.Options
}

func stubCLI(t *testing.T, code int) *stubCall {
	t.Helper()
	call := &stubCall{}
	prev := runCLI
	runCLI = func(_ context.Context, args []string, product string, id buildinfo.Info,
		newUpdater func() (*selfupdate.Updater, error), opts cli.Options) int {
		call.args, call.product, call.id = args, product, id
		call.handler = newUpdater
		call.opts = opts
		return code
	}
	t.Cleanup(func() { runCLI = prev })
	return call
}

func TestUpdateDispatchesToCanonicalCommand(t *testing.T) {
	call := stubCLI(t, 42)
	got := runUpdate([]string{"--check", "--json"})
	if got != 42 {
		t.Fatalf("runUpdate returned %d, want 42 (pass-through)", got)
	}
	if call.product != "mcp-server-recall" {
		t.Errorf("product = %q, want mcp-server-recall", call.product)
	}
	if strings.Join(call.args, " ") != "--check --json" {
		t.Errorf("args = %v, want [--check --json]", call.args)
	}
	if call.handler == nil {
		t.Error("updater constructor was not passed through")
	}
	if call.opts.Stdout == nil || call.opts.Stderr == nil || call.opts.Stdin == nil {
		t.Errorf("streams not wired: %+v", call.opts)
	}
}

func TestUpdateExitCodesPassThrough(t *testing.T) {
	for _, want := range []int{0, 1, 10} {
		stubCLI(t, want)
		if got := runUpdate([]string{"--check"}); got != want {
			t.Errorf("exit code = %d, want %d", got, want)
		}
	}
}

func TestUpdateStreamsRouteJSONToRealStdout(t *testing.T) {
	real := RealStdout
	defer func() { RealStdout = real }()
	f, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() // windows: the TempDir cleanup runs before the file may be collected
	RealStdout = f

	o := updateStreams()
	if o.Stdout != RealStdout {
		t.Error("--json output must land on RealStdout, not the rebound os.Stdout")
	}
	if o.Stderr != os.Stderr {
		t.Error("stderr must remain os.Stderr")
	}
	if o.Timeout <= 0 {
		t.Error("timeout must be set explicitly")
	}
}

func TestRootCmdHasNoUpdateSubcommand(t *testing.T) {
	for _, c := range RootCmd.Commands() {
		if c.Name() == "update" {
			t.Fatal("update must not be registered on RootCmd; main dispatches it before cobra")
		}
	}
}

func TestUpdateDoesNotInitializeConfig(t *testing.T) {
	Cfg = nil
	if code := runUpdate([]string{"--help"}); code != 0 {
		t.Fatalf("--help exit = %d, want 0", code)
	}
	if Cfg != nil {
		t.Fatal("running update initialised configuration; it must not")
	}
}

func TestDefaultBuildIdentityIsLocal(t *testing.T) {
	id := buildinfo.Identity()
	if id.Kind != buildinfo.KindLocal {
		t.Fatalf("identity kind = %v, want KindLocal (unstamped build)", id.Kind)
	}
	if err := selfupdate.NewStrictVersionPolicy().Validate(id.Current()); err == nil {
		t.Fatalf("default build identity %q validates as a release tag; it must not", id.Current())
	}
}

// hostAssetName mirrors the release matrix for the running platform.
func hostAssetName(t *testing.T) string {
	t.Helper()
	name := "mcp-server-recall-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, p := range updatePlatforms {
		if p.OS+"/"+p.Arch == runtime.GOOS+"/"+runtime.GOARCH {
			return name
		}
	}
	t.Skipf("test host %s/%s is outside the release matrix", runtime.GOOS, runtime.GOARCH)
	return ""
}

func TestUpdateCheckEndToEnd(t *testing.T) {
	t.Parallel()
	asset := hostAssetName(t)
	digest := func(b []byte) string {
		sum := sha256.Sum256(b)
		return "sha256:" + hex.EncodeToString(sum[:])
	}
	binary := []byte("fake-release-binary")
	manifest := []byte("deadbeef  " + asset + "\n")
	release := fmt.Sprintf(`{
		"id": 1,
		"tag_name": "v9.9.9",
		"html_url": "https://github.com/maccavelli/mcp-server-recall/releases/tag/v9.9.9",
		"draft": false,
		"prerelease": false,
		"immutable": true,
		"assets": [
			{"id": 1, "name": %q, "state": "uploaded", "size": %d, "digest": %q},
			{"id": 2, "name": "SHA256SUMS", "state": "uploaded", "size": %d, "digest": %q}
		]
	}`, asset, len(binary), digest(binary), len(manifest), digest(manifest))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/maccavelli/mcp-server-recall/releases/latest" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, release)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	base, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	prev := newUpdateUpdater
	newUpdateUpdater = func() (*selfupdate.Updater, error) {
		src, err := selfupdate.NewGitHubSource(selfupdate.GitHubOptions{
			Repository: updateRepository,
			Client:     srv.Client(),
			APIBaseURL: base,
			UserAgent:  "mcp-server-recall/test",
			Limits:     selfupdate.DefaultLimits(),
		})
		if err != nil {
			return nil, err
		}
		sel, err := selfupdate.NewExactAssetSelector(updatePlatforms)
		if err != nil {
			return nil, err
		}
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		inst, err := selfupdate.NewStandaloneInstaller(selfupdate.InstallOptions{
			TargetPolicy: selfupdate.TargetPolicy{AllowedRoots: []string{filepath.Dir(exe)}},
		})
		if err != nil {
			return nil, err
		}
		return selfupdate.New(selfupdate.Config{
			Source:    src,
			Versions:  selfupdate.NewStrictVersionPolicy(),
			Assets:    sel,
			Installer: inst,
			Reporter:  selfupdate.DiscardReporter(),
			Confirmer: selfupdate.NonInteractiveConfirmer(),
			Limits:    selfupdate.DefaultLimits(),
		})
	}
	t.Cleanup(func() { newUpdateUpdater = prev })

	// Buffer the streams: the run must not scribble on the test's stdout.
	var out, errb bytes.Buffer
	prevStreams := updateStreams
	updateStreams = func() cli.Options {
		return cli.Options{
			Stdout:  &out,
			Stderr:  &errb,
			Stdin:   strings.NewReader(""),
			Timeout: 10 * 1e9,
		}
	}
	t.Cleanup(func() { updateStreams = prevStreams })

	code := runUpdate([]string{"--check"})
	if code != 10 {
		t.Fatalf("--check against a newer release returned %d, want 10 (stderr: %s)", code, errb.String())
	}
	if out.Len() != 0 {
		t.Errorf("--check wrote to stdout without --json: %q", out.String())
	}
}

func TestUpdateCheckNoRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	base, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	prev := newUpdateUpdater
	newUpdateUpdater = func() (*selfupdate.Updater, error) {
		src, err := selfupdate.NewGitHubSource(selfupdate.GitHubOptions{
			Repository: updateRepository,
			Client:     srv.Client(),
			APIBaseURL: base,
			UserAgent:  "mcp-server-recall/test",
			Limits:     selfupdate.DefaultLimits(),
		})
		if err != nil {
			return nil, err
		}
		sel, err := selfupdate.NewExactAssetSelector(updatePlatforms)
		if err != nil {
			return nil, err
		}
		inst, err := selfupdate.NewStandaloneInstaller(selfupdate.InstallOptions{})
		if err != nil {
			return nil, err
		}
		return selfupdate.New(selfupdate.Config{
			Source:    src,
			Versions:  selfupdate.NewStrictVersionPolicy(),
			Assets:    sel,
			Installer: inst,
			Reporter:  selfupdate.DiscardReporter(),
			Confirmer: selfupdate.NonInteractiveConfirmer(),
			Limits:    selfupdate.DefaultLimits(),
		})
	}
	t.Cleanup(func() { newUpdateUpdater = prev })

	var out, errb bytes.Buffer
	prevStreams := updateStreams
	updateStreams = func() cli.Options {
		return cli.Options{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader(""), Timeout: 10 * 1e9}
	}
	t.Cleanup(func() { updateStreams = prevStreams })

	if code := runUpdate([]string{"--check"}); code != 1 {
		t.Fatalf("--check against a missing release returned %d, want 1 (stderr: %s)", code, errb.String())
	}
}

func TestUpdateRejectsBogusFlag(t *testing.T) {
	prev := newUpdateUpdater
	newUpdateUpdater = func() (*selfupdate.Updater, error) {
		t.Fatal("updater must not be constructed for an unparseable command line")
		return nil, errors.New("unreachable")
	}
	t.Cleanup(func() { newUpdateUpdater = prev })

	var out, errb bytes.Buffer
	prevStreams := updateStreams
	updateStreams = func() cli.Options {
		return cli.Options{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader(""), Timeout: 10 * 1e9}
	}
	t.Cleanup(func() { updateStreams = prevStreams })

	if code := runUpdate([]string{"--definitely-not-a-flag"}); code != 1 {
		t.Fatalf("bogus flag returned %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "definitely-not-a-flag") && errb.Len() == 0 {
		t.Errorf("expected a flag error on stderr, got %q", errb.String())
	}
}
