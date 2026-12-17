// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package tests

// This file is the Rust 1.1/Go suite wrapper. Go is a 1.0 peer, so it is the 1.0 end of every
// pair: the Rust 1.1 client negotiates 1.0 with it, the wire client checks its handling of
// A2A-Version, and the Go client meets the Rust 1.1 server, which serves 1.0 beside 1.1 and, in
// its second form, 1.1 alone.

import (
	ginkgo "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

var _ = ginkgo.Describe("Rust 1.1+Go", ginkgo.Ordered, ginkgo.ContinueOnFailure, ginkgo.Label("suite-rust11-go"), func() {
	var binaries fixtureBinaries

	runtime := newInteropSuiteRuntime()
	protocols := []transportProtocol{transportJSONRPC, transportREST, transportGRPC}
	fixtures := append(
		perProtocolFixtures("go", protocols, func(port int, protocol transportProtocol) (*fixtureProcess, string, error) {
			return startGoFixture(binaries, port, protocol)
		}),
		rust11Fixtures(protocols, func() fixtureBinaries { return binaries })...,
	)

	rust11Client, wireClient := rust11ClientSpecs(func() fixtureBinaries { return binaries })
	goClient := interopClientMatrixSpec{label: "go", displayName: "Go", harness: goSDKHarness{}, rejection: goSDKHarness{}}
	goServer := newInteropServerSpec(runtime, "go", "Go", "go", true, protocols...).
		enforcing(goVersionEnforcement, protocols...)
	rust11Server, rust11OnlyServer := rust11ServerSpecs(runtime, protocols)

	ginkgo.BeforeAll(func() {
		var err error

		binaries, err = buildRust11FixtureBinaries(rust11FixtureNeeds{goServer: true})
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
		[]interopServerMatrixSpec{goServer},
		nil,
	)
	registerInteropTransportMatrix(
		protocols,
		[]interopClientMatrixSpec{goClient},
		[]interopServerMatrixSpec{rust11Server, rust11OnlyServer},
		nil,
	)
})
