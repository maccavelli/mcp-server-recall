// Package main provides the self-update path for the Recall CLI.
//
// The update command is owned by go-selfupdate-lib's canonical cli package:
// it owns the flags, the prompting, the output contract and the exit codes
// (0 up to date/installed, 10 update available under --check, 1 error).
// recall only wires the product identity, the release asset set and the
// standard streams.
package main

import (
	"context"
	"net/http"
	"time"

	"github.com/maccavelli/go-selfupdate-lib/buildinfo"
	"github.com/maccavelli/go-selfupdate-lib/selfupdate"
	"github.com/maccavelli/go-selfupdate-lib/selfupdate/cli"
)

// updateRepository and updatePlatforms are this product's frozen release
// identity and matrix. A platform outside the set is rejected before any
// network call.
var (
	updateRepository = selfupdate.Repository{Owner: "maccavelli", Name: "mcp-server-recall"}
	updatePlatforms  = []selfupdate.Platform{
		{OS: "linux", Arch: "amd64"},
		{OS: "linux", Arch: "arm64"},
		{OS: "darwin", Arch: "arm64"},
		{OS: "windows", Arch: "amd64"},
	}
)

// updateOperationTimeout bounds one whole update.
const updateOperationTimeout = 15 * time.Minute

// newUpdateUpdater builds the updater the command runs with. Tests replace
// it; the seam is package-level for that reason.
var newUpdateUpdater = defaultUpdateUpdater

// runCLI is the cli.Command seam; tests replace it to assert wiring without
// involving the network.
var runCLI = cli.Command

func defaultUpdateUpdater() (*selfupdate.Updater, error) {
	limits := selfupdate.DefaultLimits()
	source, err := selfupdate.NewGitHubSource(selfupdate.GitHubOptions{
		Repository: updateRepository,
		Client:     &http.Client{Timeout: updateOperationTimeout},
		UserAgent:  updateRepository.Name + "/" + buildinfo.Identity().Current(),
		Limits:     limits,
	})
	if err != nil {
		return nil, err
	}
	selector, err := selfupdate.NewExactAssetSelector(updatePlatforms)
	if err != nil {
		return nil, err
	}
	// Standalone only. Updating Recall must never create or start a service.
	installer, err := selfupdate.NewStandaloneInstaller(selfupdate.InstallOptions{})
	if err != nil {
		return nil, err
	}
	return selfupdate.New(selfupdate.Config{
		Source:    source,
		Versions:  selfupdate.NewStrictVersionPolicy(),
		Assets:    selector,
		Installer: installer,
		Reporter:  selfupdate.DiscardReporter(),
		Confirmer: selfupdate.NonInteractiveConfirmer(),
		Limits:    limits,
	})
}

// updateStreams routes the command's streams. --json output is written to
// RealStdout (the channel a piping user expects); progress, prompts and
// errors go to stderr. recall holds os.Stdout rebound to stderr for the
// MCP server path, so RealStdout is the only safe place for protocol-purity
// violations of the stdout rule, and even those are opt-in via --json.
var updateStreams = func() cli.Options {
	o := cli.StdioOptions()
	o.Stdout = RealStdout
	o.Timeout = updateOperationTimeout
	return o
}

// runUpdate executes the canonical update command and returns its exit code.
// It never initialises configuration, opens the datastore, or touches the
// MCP machinery.
func runUpdate(args []string) int {
	return runCLI(context.Background(), args, updateRepository.Name, buildinfo.Identity(), newUpdateUpdater, updateStreams())
}
