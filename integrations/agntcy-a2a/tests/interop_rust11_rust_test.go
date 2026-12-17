// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package tests

// This file is the Rust 1.1/Rust 1.0 suite wrapper. The two Rust builds are the one place where
// both ends can speak 1.1, so the behaviors that need both (ifGenerationMatch, view) run for
// real here, and the 1.0 Rust crates are the 1.0 peer for the cases that must not.

import (
	ginkgo "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

var _ = ginkgo.Describe("Rust 1.1+Rust", ginkgo.Ordered, ginkgo.ContinueOnFailure, ginkgo.Label("suite-rust11-rust"), func() {
	var binaries fixtureBinaries

	runtime := newInteropSuiteRuntime()
	protocols := []transportProtocol{transportJSONRPC, transportREST, transportGRPC}
	fixtures := append(
		perProtocolFixtures("rust", protocols, func(port int, protocol transportProtocol) (*fixtureProcess, string, error) {
			return startRustFixture(binaries, port, protocol)
		}),
		rust11Fixtures(protocols, func() fixtureBinaries { return binaries })...,
	)

	rust11Client, wireClient := rust11ClientSpecs(func() fixtureBinaries { return binaries })
	rust10Probe := newRustProbeHarness(
		func() fixtureBinaries { return binaries },
		rustProbeOptions{
			expectPushSupported: true,
			versionErrorCodes:   map[transportProtocol]int{transportGRPC: rustGRPCVersionErrorCode},
		},
	)
	rust10Client := interopClientMatrixSpec{label: "rust", displayName: "Rust", harness: rust10Probe, rejection: rust10Probe}
	rust10Server := newInteropServerSpec(runtime, "rust", "Rust", "rust", true, protocols...).
		enforcing(rust10VersionEnforcement, protocols...)
	rust11Server, rust11OnlyServer := rust11ServerSpecs(runtime, protocols)

	ginkgo.BeforeAll(func() {
		var err error

		binaries, err = buildRust11FixtureBinaries(rust11FixtureNeeds{rust10Pair: true})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		err = startInteropSuiteFixtures(runtime, fixtures)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
	})

	ginkgo.AfterAll(func() {
		runtime.stopFixtures(fixtures)
		removeTempDir(binaries.tempDir)
	})

	// The 1.1 SDK and the wire client against both forms of the 1.1 server: both ends on 1.1.
	registerInteropTransportMatrixFull(
		protocols,
		[]interopClientMatrixSpec{rust11Client, wireClient},
		[]interopServerMatrixSpec{rust11Server, rust11OnlyServer},
		nil,
		nil,
		false,
	)
	// The 1.0 Rust crates as the other end.
	registerInteropTransportMatrix(
		protocols,
		[]interopClientMatrixSpec{rust11Client, wireClient},
		[]interopServerMatrixSpec{rust10Server},
		nil,
	)
	registerInteropTransportMatrix(
		protocols,
		[]interopClientMatrixSpec{rust10Client},
		[]interopServerMatrixSpec{rust11Server, rust11OnlyServer},
		nil,
	)
})
