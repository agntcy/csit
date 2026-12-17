// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package tests

// This file is the Rust 1.1/Python suite wrapper. Python is a 1.0 peer, so the pairs are the same
// as in the Go suite: the Rust 1.1 client and the wire client against the Python server, and the
// Python client against the Rust 1.1 server in both of its forms.

import (
	ginkgo "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

var _ = ginkgo.Describe("Rust 1.1+Python", ginkgo.Ordered, ginkgo.ContinueOnFailure, ginkgo.Label("suite-rust11-python"), func() {
	var (
		binaries     fixtureBinaries
		pythonAssets pythonFixtureAssets
	)

	runtime := newInteropSuiteRuntime()
	protocols := []transportProtocol{transportJSONRPC, transportREST, transportGRPC}
	fixtures := append(
		perProtocolFixtures("python", protocols, func(port int, protocol transportProtocol) (*fixtureProcess, string, error) {
			return startPythonFixture(pythonAssets, port, protocol)
		}),
		rust11Fixtures(protocols, func() fixtureBinaries { return binaries })...,
	)

	rust11Client, wireClient := rust11ClientSpecs(func() fixtureBinaries { return binaries })
	pythonProbe := newPythonProbeHarness(
		func() pythonFixtureAssets { return pythonAssets },
		rustProbeOptions{expectPushSupported: true},
	)
	pythonClient := interopClientMatrixSpec{label: "python", displayName: "Python", harness: pythonProbe, rejection: pythonProbe}
	pythonServer := newInteropServerSpec(runtime, "python", "Python", "python", true, protocols...).
		enforcing(pythonRESTVersionEnforcement, transportREST).
		enforcing(pythonJSONRPCVersionEnforcement, transportJSONRPC).
		enforcing(pythonGRPCVersionEnforcement, transportGRPC)
	rust11Server, rust11OnlyServer := rust11ServerSpecs(runtime, protocols)

	ginkgo.BeforeAll(func() {
		var err error

		binaries, err = buildRust11FixtureBinaries(rust11FixtureNeeds{})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		pythonAssets, err = buildPythonFixtureAssets()
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		err = startInteropSuiteFixtures(runtime, fixtures)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
	})

	ginkgo.AfterAll(func() {
		runtime.stopFixtures(fixtures)
		removeTempDir(binaries.tempDir)
	})

	registerInteropTransportMatrix(
		protocols,
		[]interopClientMatrixSpec{rust11Client, wireClient},
		[]interopServerMatrixSpec{pythonServer},
		nil,
	)
	registerInteropTransportMatrix(
		protocols,
		[]interopClientMatrixSpec{pythonClient},
		[]interopServerMatrixSpec{rust11Server, rust11OnlyServer},
		nil,
	)
})
