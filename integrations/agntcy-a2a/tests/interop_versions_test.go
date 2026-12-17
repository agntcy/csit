// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package tests

// This file is the A2A 1.1 behavior layer. The 1.0 behaviors in interop_behaviors_test.go run for
// every pair. The behaviors here depend on which A2A versions each end speaks, so they carry that
// model: a client and a server either share a version, or the client must be rejected cleanly.
// Only the Rust 1.1 SDK and the wire client speak 1.1. Go and Python are 1.0 peers, so for them
// the suite asserts the 1.0 behavior or the documented error and never a 1.1 result.

import (
	"context"
	"fmt"
	"strings"

	ginkgo "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

const (
	a2aVersion10 = "1.0"
	a2aVersion11 = "1.1"
)

type versionEnforcementMode string

const (
	// enforceExact is the A2A 3.6.2 rule: a request is served only if its Major.Minor is one the
	// interface serves, and an absent header counts as 0.3.
	enforceExact versionEnforcementMode = "exact"
	// enforceMajor accepts any minor of a served major.
	enforceMajor versionEnforcementMode = "major"
	// enforceNone serves every request whatever it asks for.
	enforceNone versionEnforcementMode = "none"
)

// versionEnforcement is how a server treats the A2A-Version of a request. Anything but exact is a
// departure from 3.6.2 that the pinned SDK build has; reason says where it comes from, and the
// suite asserts the observed behavior so that a fixed SDK fails the pair until the entry goes.
type versionEnforcement struct {
	mode versionEnforcementMode
	// rejectionStatus is the status name a rejection carries on REST and gRPC when it differs
	// from the specified FAILED_PRECONDITION.
	rejectionStatus string
	reason          string
}

func (enforcement versionEnforcement) conformant() bool {
	return enforcement.mode == "" || (enforcement.mode == enforceExact && enforcement.rejectionStatus == "")
}

func (enforcement versionEnforcement) accepts(served []string, header string) bool {
	requested := header
	if requested == "" {
		requested = "0.3"
	}

	switch enforcement.mode {
	case enforceNone:
		return true
	case enforceMajor:
		return versionMajor(requested) == versionMajor(served[0])
	default:
		for _, version := range served {
			if version == requested {
				return true
			}
		}

		return false
	}
}

func (enforcement versionEnforcement) expectedRejectionStatus(protocol transportProtocol) string {
	if enforcement.rejectionStatus != "" {
		return enforcement.rejectionStatus
	}
	if protocol == transportREST || protocol == transportGRPC {
		return "FAILED_PRECONDITION"
	}

	return ""
}

func versionMajor(version string) string {
	major, _, _ := strings.Cut(version, ".")
	return major
}

func versionsOrDefault(versions []string) []string {
	if len(versions) == 0 {
		return []string{a2aVersion10}
	}

	return versions
}

func sharesVersion(client []string, server []string) bool {
	for _, clientVersion := range versionsOrDefault(client) {
		for _, serverVersion := range versionsOrDefault(server) {
			if clientVersion == serverVersion {
				return true
			}
		}
	}

	return false
}

func (spec interopServerMatrixSpec) enforcementFor(protocol transportProtocol) versionEnforcement {
	enforcement := spec.enforcement[protocol]
	if enforcement.mode == "" {
		enforcement.mode = enforceExact
	}

	return enforcement
}

func serves(versions []string, version string) bool {
	for _, served := range versions {
		if served == version {
			return true
		}
	}

	return false
}

// interop11Harness is a client that takes part in the 1.1 behaviors.
type interop11Harness interface {
	AssertVersion(ctx context.Context, target interopTarget)
	AssertTaskExchange(ctx context.Context, target interopTarget)
	AssertIfGenerationMatch(ctx context.Context, target interopTarget)
	AssertTaskView(ctx context.Context, target interopTarget)
}

// versionRejectionHarness is a 1.0 client asserting that a server serving no 1.0 interface answers
// with VersionNotSupported rather than a transport failure or a silent downgrade.
type versionRejectionHarness interface {
	AssertVersionRejected(ctx context.Context, target interopTarget)
}

type interop11BehaviorSpec struct {
	name   string
	labels []string
	run    func(ctx context.Context, harness interop11Harness, target interopTarget)
}

var interop11BehaviorSpecs = []interop11BehaviorSpec{
	{
		name:   "version",
		labels: []string{"behavior-version"},
		run: func(ctx context.Context, harness interop11Harness, target interopTarget) {
			harness.AssertVersion(ctx, target)
		},
	},
	{
		name:   "task-exchange",
		labels: []string{"behavior-task-exchange"},
		run: func(ctx context.Context, harness interop11Harness, target interopTarget) {
			harness.AssertTaskExchange(ctx, target)
		},
	},
	{
		name:   "if-generation-match",
		labels: []string{"behavior-if-generation-match"},
		run: func(ctx context.Context, harness interop11Harness, target interopTarget) {
			harness.AssertIfGenerationMatch(ctx, target)
		},
	},
	{
		name:   "task-view",
		labels: []string{"behavior-task-view"},
		run: func(ctx context.Context, harness interop11Harness, target interopTarget) {
			harness.AssertTaskView(ctx, target)
		},
	},
}

func (specCase interopSpecCase) hasNoBehaviors() bool {
	if specCase.incompatible {
		return specCase.rejection == nil
	}

	return specCase.harness == nil && specCase.harness11 == nil
}

func registerInterop11Behaviors(specCase interopSpecCase) {
	if specCase.harness11 == nil {
		return
	}

	for _, behavior := range interop11BehaviorSpecs {
		behavior := behavior
		labels := append(append([]string{}, specCase.labels...), behavior.labels...)
		ginkgo.It(behavior.name, ginkgo.Label(labels...), func(ctx ginkgo.SpecContext) {
			requestCtx, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()

			behavior.run(requestCtx, specCase.harness11, specCase.target())
		})
	}
}

func registerVersionRejection(specCase interopSpecCase) {
	labels := append(append([]string{}, specCase.labels...), "behavior-version")
	ginkgo.It("version-rejected", ginkgo.Label(labels...), func(ctx ginkgo.SpecContext) {
		requestCtx, cancel := context.WithTimeout(ctx, probeTimeout)
		defer cancel()

		specCase.rejection.AssertVersionRejected(requestCtx, specCase.target())
	})
}

func (harness externalProbeHarness) assertScenario11(
	ctx context.Context,
	target interopTarget,
	scenario probeScenario,
) {
	options := harness.optionsForScenario(scenario)
	options.serverVersions = target.serverVersions

	output, err := harness.run(ctx, target.baseURL, target.serverPrefix, options)
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), output)
}

func (harness externalProbeHarness) AssertVersion(ctx context.Context, target interopTarget) {
	harness.assertScenario11(ctx, target, probeScenarioVersion)
}

func (harness externalProbeHarness) AssertTaskExchange(ctx context.Context, target interopTarget) {
	harness.assertScenario11(ctx, target, probeScenarioTaskExchange)
}

func (harness externalProbeHarness) AssertIfGenerationMatch(ctx context.Context, target interopTarget) {
	harness.assertScenario11(ctx, target, probeScenarioIfGenerationMatch)
}

func (harness externalProbeHarness) AssertTaskView(ctx context.Context, target interopTarget) {
	harness.assertScenario11(ctx, target, probeScenarioTaskView)
}

func (harness externalProbeHarness) AssertVersionRejected(ctx context.Context, target interopTarget) {
	options := harness.optionsForScenario(probeScenarioVersionRejected)
	options.expectedVersionErrorCode = harness.options.versionErrorCodes[target.protocol]
	if options.expectedVersionErrorCode != 0 {
		ginkgo.AddReportEntry(
			"known deviation",
			fmt.Sprintf(
				"the client reports code %d for a rejected version on %s; the spec code is -32009",
				options.expectedVersionErrorCode, target.protocol,
			),
		)
	}

	output, err := harness.run(ctx, target.baseURL, target.serverPrefix, options)
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), output)
}

func newRust11ProbeHarness(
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
			return runRust11Probe(ctx, getBinaries(), baseURL, serverPrefix, options)
		},
	}
}

// The version checks of the pinned 1.0 builds. Each differs from spec 3.6.2, which asks for an
// exact Major.Minor match and treats an absent header as 0.3; the entries record what the pinned
// build does so that a fixed SDK turns the pair red and the entry gets removed.
var (
	goVersionEnforcement = versionEnforcement{
		mode:   enforceNone,
		reason: "a2a-go 2.4.0 does not check A2A-Version on the server; 2.5.0 added a Major.Minor check",
	}
	rust10VersionEnforcement = versionEnforcement{
		mode:   enforceNone,
		reason: "a2a-server-lf 0.3.0 does not check A2A-Version; the dev-1.1 build negotiates it",
	}
	pythonRESTVersionEnforcement = versionEnforcement{
		mode:            enforceMajor,
		rejectionStatus: "UNIMPLEMENTED",
		reason: "a2a-sdk 1.0.2 compares only the major of A2A-Version (version_validator.py, contrary to its docstring) " +
			"and reports a rejection as UNIMPLEMENTED where 3.3.2 maps VersionNotSupportedError to FAILED_PRECONDITION",
	}
	pythonJSONRPCVersionEnforcement = versionEnforcement{
		mode:   enforceNone,
		reason: "the csit Python fixture rewrites A2A-Version to 1.0 on every JSON-RPC request, so the SDK check never sees the client's value",
	}
	pythonGRPCVersionEnforcement = versionEnforcement{
		mode:   enforceNone,
		reason: "a2a-sdk 1.0.2's gRPC handler never reads a2a-version (only the REST and JSON-RPC dispatchers call validate_version)",
	}
)

// rustGRPCVersionErrorCode is what the 1.0 Rust client (a2a-grpc 0.2.2) reports for a rejected
// version over gRPC: it maps FAILED_PRECONDITION to TaskNotCancelable without reading the
// ErrorInfo reason that tells the errors apart (spec 3.3.2).
const rustGRPCVersionErrorCode = -32002
