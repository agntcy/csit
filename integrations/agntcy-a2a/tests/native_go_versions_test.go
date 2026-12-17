// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package tests

// This file holds the native Go client's part of the A2A 1.1 behaviors. The Go SDK speaks 1.0
// only and has no field for ifGenerationMatch or view, so its one 1.1 behavior is the error it
// gets from a server that serves no 1.0 interface.

import (
	"context"
	"errors"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	ginkgo "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// goRESTErrorsOpaque is true where the Go client cannot read the server's REST errors. The Rust
// 1.1 server writes every body as application/a2a+json, which the 1.1 spec asks for (11.1), and
// a2a-go 2.4.0 decodes an error body only when it is application/json, so any REST error reaches
// the caller as ErrServerError. a2a-go 2.7.0 decodes the new type, so a bump ends this.
func (target interopTarget) goRESTErrorsOpaque() bool {
	return target.protocol == transportREST && strings.HasPrefix(target.serverLabel, "rust11")
}

func assertGoRESTErrorOpaque(err error, kind string) {
	gomega.Expect(err).To(gomega.HaveOccurred(), kind)
	gomega.Expect(errors.Is(err, a2a.ErrServerError)).To(gomega.BeTrue(), kind+": "+err.Error())
	ginkgo.AddReportEntry(
		"known deviation",
		"a2a-go 2.4.0 reads a REST error only as application/json; the Rust 1.1 server sends application/a2a+json, so the typed error is lost",
	)
}

func (goSDKHarness) AssertVersionRejected(ctx context.Context, target interopTarget) {
	client, err := newGoClient(ctx, target.baseURL)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	_, err = goClientSendTask(ctx, client, requestText, false)
	if target.goRESTErrorsOpaque() {
		assertGoRESTErrorOpaque(err, "version rejection")
		return
	}

	gomega.Expect(err).To(gomega.HaveOccurred())
	gomega.Expect(errors.Is(err, a2a.ErrVersionNotSupported)).To(gomega.BeTrue(), err.Error())
}
