// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package tests

// This file isolates the Rust 1.1 fixture build, startup and probe path. The 1.1 fixture is a
// separate Cargo project from the 1.0 one because the two pin different a2a-rs builds, so a suite
// that needs both builds both into the same temp dir under different target dirs.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type rust11FixtureNeeds struct {
	goServer   bool
	rust10Pair bool
}

func buildRust11Fixtures(root string, targetDir string) error {
	buildCtx, cancel := context.WithTimeout(context.Background(), buildTimeout)
	defer cancel()

	rustBuild := exec.CommandContext(
		buildCtx,
		"cargo",
		"build",
		"--manifest-path",
		filepath.Join(root, "fixtures", "rust-1-1", "Cargo.toml"),
		"--bins",
		"--target-dir",
		targetDir,
	)
	rustBuild.Dir = root
	if output, err := rustBuild.CombinedOutput(); err != nil {
		return fmt.Errorf("build rust 1.1 fixtures: %w\n%s", err, string(output))
	}

	return nil
}

func buildRust11FixtureBinaries(needs rust11FixtureNeeds) (fixtureBinaries, error) {
	root := componentRoot()
	tempDir, err := os.MkdirTemp("", "agntcy-a2a-rust11-")
	if err != nil {
		return fixtureBinaries{}, fmt.Errorf("create temp dir: %w", err)
	}

	rust11Target := filepath.Join(tempDir, "cargo-target-1-1")
	binaries := fixtureBinaries{
		tempDir:      tempDir,
		rust11Server: filepath.Join(rust11Target, "debug", executableName("interop-rust-1-1-server")),
		rust11Probe:  filepath.Join(rust11Target, "debug", executableName("interop-rust-1-1-probe")),
	}
	fail := func(err error) (fixtureBinaries, error) {
		_ = os.RemoveAll(tempDir)
		return fixtureBinaries{}, err
	}

	if err := buildRust11Fixtures(root, rust11Target); err != nil {
		return fail(err)
	}
	if needs.goServer {
		binaries.goServer = filepath.Join(tempDir, executableName("go-jsonrpc-server"))
		if err := buildGoFixture(root, binaries.goServer); err != nil {
			return fail(err)
		}
	}
	if needs.rust10Pair {
		rust10Target := filepath.Join(tempDir, "cargo-target")
		binaries.rustServer = filepath.Join(rust10Target, "debug", executableName("interop-rust-server"))
		binaries.rustProbe = filepath.Join(rust10Target, "debug", executableName("interop-rust-probe"))
		if err := buildRustFixtures(root, rust10Target); err != nil {
			return fail(err)
		}
	}

	return binaries, nil
}

func startRust11Fixture(
	binaries fixtureBinaries,
	port int,
	protocol transportProtocol,
	versions ...string,
) (*fixtureProcess, string, error) {
	process, baseURL, err := startNativeFixtureWithArgs(
		fmt.Sprintf("rust11-%s-server", protocol),
		binaries.rust11Server,
		port,
		protocol,
		"--versions",
		strings.Join(versions, ","),
	)
	if err != nil {
		return nil, "", err
	}

	return process, baseURL, nil
}

func runRust11Probe(
	ctx context.Context,
	binaries fixtureBinaries,
	baseURL string,
	serverPrefix string,
	options rustProbeOptions,
) (string, error) {
	args := appendProbeOptions([]string{
		"--card-url",
		baseURL,
		"--server-prefix",
		serverPrefix,
	}, options)

	cmd := exec.CommandContext(ctx, binaries.rust11Probe, args...)
	cmd.Dir = componentRoot()

	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("rust 1.1 probe failed: %w\n%s", err, string(output))
	}

	return string(output), nil
}

// perProtocolFixtures declares one fixture of the same kind per transport.
func perProtocolFixtures(
	label string,
	protocols []transportProtocol,
	start func(port int, protocol transportProtocol) (*fixtureProcess, string, error),
) []interopSuiteFixtureSpec {
	fixtures := make([]interopSuiteFixtureSpec, 0, len(protocols))
	for _, protocol := range protocols {
		protocol := protocol
		fixtures = append(fixtures, interopSuiteFixtureSpec{
			label:    label,
			protocol: protocol,
			start: func() (*fixtureProcess, string, error) {
				return start(findFreePort(), protocol)
			},
		})
	}

	return fixtures
}

// rust11Fixtures is the Rust 1.1 server twice: serving 1.0 and 1.1 on one interface list, and
// serving 1.1 alone.
func rust11Fixtures(protocols []transportProtocol, getBinaries func() fixtureBinaries) []interopSuiteFixtureSpec {
	fixtures := perProtocolFixtures("rust11", protocols, func(port int, protocol transportProtocol) (*fixtureProcess, string, error) {
		return startRust11Fixture(getBinaries(), port, protocol, a2aVersion10, a2aVersion11)
	})

	return append(fixtures, perProtocolFixtures("rust11only", protocols, func(port int, protocol transportProtocol) (*fixtureProcess, string, error) {
		return startRust11Fixture(getBinaries(), port, protocol, a2aVersion11)
	})...)
}

func rust11ServerSpecs(
	runtime *interopSuiteRuntime,
	protocols []transportProtocol,
) (interopServerMatrixSpec, interopServerMatrixSpec) {
	dual := newInteropServerSpec(runtime, "rust11", "Rust 1.1", "rust", true, protocols...).
		serving(a2aVersion10, a2aVersion11)
	only := newInteropServerSpec(runtime, "rust11only", "Rust 1.1 only", "rust", true, protocols...).
		serving(a2aVersion11)

	return dual, only
}

// rust11ClientSpecs are the two clients that speak 1.1: the Rust 1.1 SDK and the wire client.
func rust11ClientSpecs(getBinaries func() fixtureBinaries) (interopClientMatrixSpec, interopClientMatrixSpec) {
	probe := newRust11ProbeHarness(getBinaries, rustProbeOptions{expectPushSupported: true})
	versions := []string{a2aVersion10, a2aVersion11}

	return interopClientMatrixSpec{
		label:       "rust11",
		displayName: "Rust 1.1",
		harness:     probe,
		versions:    versions,
		harness11:   probe,
	}, interopClientMatrixSpec{
		label:       "wire",
		displayName: "Wire",
		versions:    versions,
		harness11:   wireHarness{},
	}
}
