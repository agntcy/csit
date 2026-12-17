// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package tests

// This file is the shared behavior layer for the interop suite. It defines the behavior slices,
// the harness interface each SDK must satisfy, and the helpers that expand client/server matrices
// into labeled Ginkgo specs.
// To add a new cross-SDK test, add a behavior entry here and implement it for each harness that
// should participate. Use the wrapper files only to declare which clients, servers, and overrides
// are in a suite.

import (
	"context"
	"fmt"

	ginkgo "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

type interopTarget struct {
	baseURL             string
	serverPrefix        string
	expectPushSupported bool

	// The fields below describe the server for the A2A 1.1 behaviors; the 1.0 behaviors ignore them.
	protocol       transportProtocol
	serverLabel    string
	serverVersions []string
	enforcement    versionEnforcement
}

type interopHarness interface {
	AssertTaskStreaming(ctx context.Context, target interopTarget)
	AssertTaskLifecycle(ctx context.Context, target interopTarget)
	AssertPushConfig(ctx context.Context, target interopTarget)
	AssertScenarioParity(ctx context.Context, target interopTarget)
}

type interopSpecCase struct {
	name    string
	labels  []string
	harness interopHarness
	target  func() interopTarget

	// The A2A 1.1 behaviors. A case where client and server share no version runs only the
	// rejection behavior, because the client cannot talk to the server at all.
	harness11    interop11Harness
	rejection    versionRejectionHarness
	incompatible bool
}

type interopBehaviorSpec struct {
	name   string
	labels []string
	run    func(ctx context.Context, harness interopHarness, target interopTarget)
}

type interopClientMatrixSpec struct {
	label       string
	displayName string
	harness     interopHarness

	// versions is the A2A versions the client speaks; nil means 1.0 only. harness11 runs the 1.1
	// behaviors, and rejection asserts the error a client gets from a server it cannot negotiate
	// with. A client that sets neither takes part in the 1.0 behaviors only.
	versions  []string
	harness11 interop11Harness
	rejection versionRejectionHarness
}

type interopServerMatrixSpec struct {
	label               string
	displayName         string
	serverPrefix        string
	expectPushSupported bool
	urls                map[transportProtocol]func() string

	// versions is the A2A versions the server serves; nil means 1.0 only.
	versions    []string
	enforcement map[transportProtocol]versionEnforcement
}

func (spec interopServerMatrixSpec) serving(versions ...string) interopServerMatrixSpec {
	spec.versions = versions
	return spec
}

func (spec interopServerMatrixSpec) enforcing(
	enforcement versionEnforcement,
	protocols ...transportProtocol,
) interopServerMatrixSpec {
	merged := make(map[transportProtocol]versionEnforcement, len(spec.enforcement)+len(protocols))
	for protocol, existing := range spec.enforcement {
		merged[protocol] = existing
	}
	for _, protocol := range protocols {
		merged[protocol] = enforcement
	}
	spec.enforcement = merged

	return spec
}

var sharedInteropBehaviorSpecs = []interopBehaviorSpec{
	{
		name:   "task-streaming",
		labels: []string{"behavior-core", "behavior-task-streaming"},
		run: func(ctx context.Context, harness interopHarness, target interopTarget) {
			harness.AssertTaskStreaming(ctx, target)
		},
	},
	{
		name:   "task-lifecycle",
		labels: []string{"behavior-core", "behavior-lifecycle"},
		run: func(ctx context.Context, harness interopHarness, target interopTarget) {
			harness.AssertTaskLifecycle(ctx, target)
		},
	},
	{
		name:   "push-config",
		labels: []string{"behavior-core", "behavior-push-config"},
		run: func(ctx context.Context, harness interopHarness, target interopTarget) {
			harness.AssertPushConfig(ctx, target)
		},
	},
	{
		name:   "scenario-parity",
		labels: []string{"behavior-parity"},
		run: func(ctx context.Context, harness interopHarness, target interopTarget) {
			harness.AssertScenarioParity(ctx, target)
		},
	},
}

func interopTargetFor(
	protocol transportProtocol,
	server interopServerMatrixSpec,
	getBaseURL func() string,
) func() interopTarget {
	return func() interopTarget {
		return interopTarget{
			baseURL:             getBaseURL(),
			serverPrefix:        server.serverPrefix,
			expectPushSupported: server.expectPushSupported,
			protocol:            protocol,
			serverLabel:         server.label,
			serverVersions:      versionsOrDefault(server.versions),
			enforcement:         server.enforcementFor(protocol),
		}
	}
}

func runInteropBehavior(
	harness interopHarness,
	target func() interopTarget,
	behavior interopBehaviorSpec,
) func(ctx ginkgo.SpecContext) {
	return func(ctx ginkgo.SpecContext) {
		requestCtx, cancel := context.WithTimeout(ctx, probeTimeout)
		defer cancel()

		behavior.run(requestCtx, harness, target())
	}
}

func registerInteropCaseContexts(cases ...interopSpecCase) {
	for _, specCase := range cases {
		specCase := specCase
		ginkgo.Context(specCase.name, func() {
			if specCase.incompatible {
				registerVersionRejection(specCase)
				return
			}

			if specCase.harness != nil {
				for _, behavior := range sharedInteropBehaviorSpecs {
					behavior := behavior
					labels := append(append([]string{}, specCase.labels...), behavior.labels...)
					ginkgo.It(
						behavior.name,
						ginkgo.Label(labels...),
						runInteropBehavior(specCase.harness, specCase.target, behavior),
					)
				}
			}

			registerInterop11Behaviors(specCase)
		})
	}
}

func registerInteropTransportMatrix(
	protocols []transportProtocol,
	clients []interopClientMatrixSpec,
	servers []interopServerMatrixSpec,
	pairLabelOverrides map[string]string,
) {
	registerInteropTransportMatrixFull(protocols, clients, servers, pairLabelOverrides, nil, true)
}

func registerInteropTransportMatrixWithOverrides(
	protocols []transportProtocol,
	clients []interopClientMatrixSpec,
	servers []interopServerMatrixSpec,
	pairLabelOverrides map[string]string,
	harnessOverrides map[string]interopHarness,
) {
	registerInteropTransportMatrixFull(protocols, clients, servers, pairLabelOverrides, harnessOverrides, true)
}

func registerInteropSelfTestMatrix(
	protocols []transportProtocol,
	clients []interopClientMatrixSpec,
	servers []interopServerMatrixSpec,
) {
	registerInteropTransportMatrixFull(protocols, clients, servers, nil, nil, false)
}

func registerInteropTransportMatrixFull(
	protocols []transportProtocol,
	clients []interopClientMatrixSpec,
	servers []interopServerMatrixSpec,
	pairLabelOverrides map[string]string,
	harnessOverrides map[string]interopHarness,
	skipSelfPairs bool,
) {
	for _, protocol := range protocols {
		protocol := protocol
		cases := interopCasesForProtocol(protocol, clients, servers, pairLabelOverrides, harnessOverrides, skipSelfPairs)
		if len(cases) == 0 {
			continue
		}

		ginkgo.Context(interopTransportContextName(protocol), func() {
			registerInteropCaseContexts(cases...)
		})
	}
}

func interopCasesForProtocol(
	protocol transportProtocol,
	clients []interopClientMatrixSpec,
	servers []interopServerMatrixSpec,
	pairLabelOverrides map[string]string,
	harnessOverrides map[string]interopHarness,
	skipSelfPairs bool,
) []interopSpecCase {
	cases := make([]interopSpecCase, 0, len(clients)*len(servers))
	for _, client := range clients {
		for _, server := range servers {
			if skipSelfPairs && client.label == server.label {
				continue
			}
			pairKey := interopPairKey(client.label, server.label)
			getBaseURL := server.urls[protocol]
			if getBaseURL == nil {
				continue
			}

			harness := client.harness
			if override, ok := harnessOverrides[pairKey]; ok {
				harness = override
			}

			specCase := interopSpecCase{
				name:         interopCaseName(protocol, client.displayName, server.displayName),
				labels:       []string{string(protocol), interopPairLabel(client.label, server.label, pairLabelOverrides)},
				harness:      harness,
				target:       interopTargetFor(protocol, server, getBaseURL),
				harness11:    client.harness11,
				rejection:    client.rejection,
				incompatible: !sharesVersion(client.versions, server.versions),
			}
			if specCase.hasNoBehaviors() {
				continue
			}

			cases = append(cases, specCase)
		}
	}

	return cases
}

func interopTransportContextName(protocol transportProtocol) string {
	return string(protocol)
}

func interopCaseName(_ transportProtocol, clientDisplayName string, serverDisplayName string) string {
	return fmt.Sprintf("%s→%s", clientDisplayName, serverDisplayName)
}

func interopPairLabel(clientLabel string, serverLabel string, overrides map[string]string) string {
	if label, ok := overrides[interopPairKey(clientLabel, serverLabel)]; ok {
		return label
	}

	return clientLabel + "-" + serverLabel
}

func interopPairKey(clientLabel string, serverLabel string) string {
	return clientLabel + ":" + serverLabel
}

type probeHarnessRunner func(
	ctx context.Context,
	baseURL string,
	serverPrefix string,
	options rustProbeOptions,
) (string, error)

type externalProbeHarness struct {
	options rustProbeOptions
	run     probeHarnessRunner
}

func (harness externalProbeHarness) optionsForScenario(scenario probeScenario) rustProbeOptions {
	options := harness.options
	options.scenario = scenario
	return options
}

func (harness externalProbeHarness) assertScenario(
	ctx context.Context,
	target interopTarget,
	scenario probeScenario,
) {
	output, err := harness.run(
		ctx,
		target.baseURL,
		target.serverPrefix,
		harness.optionsForScenario(scenario),
	)
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), output)
}

func (harness externalProbeHarness) AssertTaskStreaming(ctx context.Context, target interopTarget) {
	harness.assertScenario(ctx, target, probeScenarioTaskStreaming)
}

func (harness externalProbeHarness) AssertTaskLifecycle(ctx context.Context, target interopTarget) {
	harness.assertScenario(ctx, target, probeScenarioTaskLifecycle)
}

func (harness externalProbeHarness) AssertPushConfig(ctx context.Context, target interopTarget) {
	harness.assertScenario(ctx, target, probeScenarioPushConfig)
}

func (harness externalProbeHarness) AssertScenarioParity(ctx context.Context, target interopTarget) {
	harness.assertScenario(ctx, target, probeScenarioParity)
}

func newRustProbeHarness(
	getBinaries func() fixtureBinaries,
	options rustProbeOptions,
) externalProbeHarness {
	return externalProbeHarness{
		options: options,
		run: func(
			ctx context.Context,
			baseURL string,
			serverPrefix string,
			options rustProbeOptions,
		) (string, error) {
			return runRustProbe(ctx, getBinaries(), baseURL, serverPrefix, options)
		},
	}
}

func newDotNetProbeHarness(
	getBinaries func() dotNetFixtureBinaries,
	options dotNetProbeOptions,
) externalProbeHarness {
	return externalProbeHarness{
		options: options,
		run: func(
			ctx context.Context,
			baseURL string,
			serverPrefix string,
			options rustProbeOptions,
		) (string, error) {
			return runDotNetProbe(ctx, getBinaries(), baseURL, serverPrefix, options)
		},
	}
}

func newPythonProbeHarness(
	getAssets func() pythonFixtureAssets,
	options rustProbeOptions,
) externalProbeHarness {
	return externalProbeHarness{
		options: options,
		run: func(
			ctx context.Context,
			baseURL string,
			serverPrefix string,
			options rustProbeOptions,
		) (string, error) {
			return runPythonProbe(ctx, getAssets(), baseURL, serverPrefix, options)
		},
	}
}
