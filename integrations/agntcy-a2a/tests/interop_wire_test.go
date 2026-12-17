// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package tests

// This file is the wire client of the A2A 1.1 behaviors. No Go or Python SDK speaks 1.1, so the
// server side of every pair is checked by a client that writes the request itself: it sets
// A2A-Version, adds the 1.1 request fields (ifGenerationMatch, view, taskView) and reads the 1.1
// response fields back. Over JSON-RPC and REST it is plain HTTP and JSON. Over gRPC it uses the 1.0
// protobuf types and adds or reads the 1.1 fields as unknown fields, which is how a 1.0 client
// sees them on the wire.
// Against a server that serves 1.1 it asserts the 1.1 behavior. Against a 1.0 server it asserts
// the 1.0 behavior and never a 1.1 result.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/a2aproject/a2a-go/v2/a2apb/v1"
	ginkgo "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
)

const (
	wireViewSummary = "TASK_VIEW_SUMMARY"
	wireViewFull    = "TASK_VIEW_FULL"

	wireReasonVersion    = "VERSION_NOT_SUPPORTED"
	wireReasonGeneration = "TASK_GENERATION_MISMATCH"

	jsonRPCVersionNotSupported = -32009
	jsonRPCGenerationMismatch  = -32010
	jsonRPCInvalidParams       = -32602
	jsonRPCParseError          = -32700
)

// Field numbers the 1.1 proto adds to Task, SendMessageConfiguration and GetTaskRequest.
const (
	protoTaskGeneration          protowire.Number = 7
	protoTaskTimeline            protowire.Number = 8
	protoTaskUpdatedAt           protowire.Number = 9
	protoTaskCreatedAt           protowire.Number = 10
	protoTimelineGeneration      protowire.Number = 3
	protoConfigIfGenerationMatch protowire.Number = 5
	protoConfigTaskView          protowire.Number = 6
	protoGetCurrentGeneration    protowire.Number = 4
	protoGetView                 protowire.Number = 5
	protoTaskViewSummary                          = 2
	protoTaskViewFull                             = 1
)

type wireErrorKind string

const (
	wireErrorVersion    wireErrorKind = "version-not-supported"
	wireErrorGeneration wireErrorKind = "generation-mismatch"
	wireErrorInvalid    wireErrorKind = "invalid-request"
	wireErrorOther      wireErrorKind = "other"
)

type wireMismatch struct {
	taskID   string
	expected int64
	current  int64
}

type wireError struct {
	kind wireErrorKind
	// jsonRPCCode, httpStatus and status are the transport's own words for the error; status is
	// the REST body status or the gRPC code, in SCREAMING_SNAKE_CASE.
	jsonRPCCode int
	httpStatus  int
	status      string
	reason      string
	mismatch    *wireMismatch
	text        string
}

func (err *wireError) String() string {
	return fmt.Sprintf(
		"%s (jsonrpc=%d http=%d status=%s reason=%s): %s",
		err.kind, err.jsonRPCCode, err.httpStatus, err.status, err.reason, err.text,
	)
}

// wireTask is the part of a task the 1.1 behaviors look at, the same for every transport.
type wireTask struct {
	id           string
	state        string
	text         string
	generation   int64
	timelineGens []int64
	history      int
	artifacts    int
	// fields11 and artifactFields11 name the 1.1-only fields the response carried.
	fields11         []string
	artifactFields11 []string
}

func (task *wireTask) has(field string) bool {
	for _, present := range task.fields11 {
		if present == field {
			return true
		}
	}

	return false
}

type wireResult struct {
	task *wireTask
	err  *wireError
}

type wireSend struct {
	version   string // "" sends no A2A-Version
	viaQuery  bool   // send the version as ?A2A-Version= instead of the header (HTTP only)
	text      string
	taskID    string
	contextID string
	guard     *int64
	taskView  string
}

type wireGet struct {
	version string
	taskID  string
	view    string
}

type wireClient struct {
	protocol transportProtocol
	endpoint string
	http     *http.Client
	conn     *grpc.ClientConn
	grpc     a2apb.A2AServiceClient
}

type wireCard struct {
	SupportedInterfaces []struct {
		URL             string `json:"url"`
		ProtocolBinding string `json:"protocolBinding"`
		ProtocolVersion string `json:"protocolVersion"`
	} `json:"supportedInterfaces"`
}

func newWireClient(ctx context.Context, baseURL string, protocol transportProtocol) (*wireClient, error) {
	httpClient := &http.Client{}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/.well-known/agent-card.json", nil)
	if err != nil {
		return nil, err
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	var card wireCard
	if err := json.NewDecoder(response.Body).Decode(&card); err != nil {
		return nil, fmt.Errorf("decode agent card: %w", err)
	}

	binding := map[transportProtocol]string{
		transportJSONRPC: "JSONRPC",
		transportREST:    "HTTP+JSON",
		transportGRPC:    "GRPC",
	}[protocol]
	for _, candidate := range card.SupportedInterfaces {
		if candidate.ProtocolBinding != binding {
			continue
		}

		wire := &wireClient{protocol: protocol, endpoint: strings.TrimRight(candidate.URL, "/"), http: httpClient}
		if protocol == transportGRPC {
			address := strings.TrimPrefix(strings.TrimPrefix(wire.endpoint, "http://"), "https://")
			wire.conn, err = grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				return nil, err
			}
			wire.grpc = a2apb.NewA2AServiceClient(wire.conn)
		}

		return wire, nil
	}

	return nil, fmt.Errorf("agent card lists no %s interface", binding)
}

func (wire *wireClient) close() {
	if wire.conn != nil {
		_ = wire.conn.Close()
	}
}

func wireMessage(request wireSend) map[string]any {
	message := map[string]any{
		"messageId": fmt.Sprintf("wire-%d", wireMessageCounter()),
		"role":      "ROLE_USER",
		"parts":     []any{map[string]any{"text": request.text}},
	}
	if request.taskID != "" {
		message["taskId"] = request.taskID
	}
	if request.contextID != "" {
		message["contextId"] = request.contextID
	}

	return message
}

var wireCounter atomic.Int64

func wireMessageCounter() int64 {
	return wireCounter.Add(1)
}

func (wire *wireClient) send(ctx context.Context, request wireSend) wireResult {
	switch wire.protocol {
	case transportGRPC:
		return wire.sendGRPC(ctx, request)
	case transportREST:
		body := map[string]any{"message": wireMessage(request)}
		if configuration := wireConfiguration(request); configuration != nil {
			body["configuration"] = configuration
		}

		return wire.doHTTP(ctx, http.MethodPost, "/message:send", request.version, request.viaQuery, body, "task")
	default:
		params := map[string]any{"message": wireMessage(request)}
		if configuration := wireConfiguration(request); configuration != nil {
			params["configuration"] = configuration
		}

		return wire.doJSONRPC(ctx, request.version, request.viaQuery, "SendMessage", params, "task")
	}
}

func wireConfiguration(request wireSend) map[string]any {
	configuration := map[string]any{}
	if request.guard != nil {
		configuration["ifGenerationMatch"] = strconv.FormatInt(*request.guard, 10)
	}
	if request.taskView != "" {
		configuration["taskView"] = request.taskView
	}
	if len(configuration) == 0 {
		return nil
	}

	return configuration
}

func (wire *wireClient) get(ctx context.Context, request wireGet) wireResult {
	switch wire.protocol {
	case transportGRPC:
		return wire.getGRPC(ctx, request)
	case transportREST:
		path := "/tasks/" + url.PathEscape(request.taskID)
		if request.view != "" {
			path += "?view=" + request.view
		}

		return wire.doHTTP(ctx, http.MethodGet, path, request.version, false, nil, "")
	default:
		params := map[string]any{"id": request.taskID}
		if request.view != "" {
			params["view"] = request.view
		}

		return wire.doJSONRPC(ctx, request.version, false, "GetTask", params, "")
	}
}

func (wire *wireClient) doJSONRPC(
	ctx context.Context,
	version string,
	viaQuery bool,
	method string,
	params map[string]any,
	resultKey string,
) wireResult {
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	status, body := wire.roundTrip(ctx, http.MethodPost, wire.endpoint, version, viaQuery, payload)

	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	gomega.Expect(json.Unmarshal(body, &envelope)).To(gomega.Succeed(), "JSON-RPC response (HTTP %d): %s", status, body)

	if envelope.Error != nil {
		reason, metadata := errorInfoFromJSON(envelope.Error.Data)
		return wireResult{err: classifyWireError(&wireError{
			jsonRPCCode: envelope.Error.Code,
			httpStatus:  status,
			reason:      reason,
			text:        envelope.Error.Message,
		}, metadata)}
	}

	return wire.parseJSONTask(envelope.Result, resultKey, status)
}

func (wire *wireClient) doHTTP(
	ctx context.Context,
	method string,
	path string,
	version string,
	viaQuery bool,
	body map[string]any,
	resultKey string,
) wireResult {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
	}

	status, responseBody := wire.roundTrip(ctx, method, wire.endpoint+path, version, viaQuery, payload)
	if status >= http.StatusBadRequest {
		var envelope struct {
			Error struct {
				Status  string          `json:"status"`
				Message string          `json:"message"`
				Details json.RawMessage `json:"details"`
			} `json:"error"`
		}
		_ = json.Unmarshal(responseBody, &envelope)
		reason, metadata := errorInfoFromJSON(envelope.Error.Details)

		return wireResult{err: classifyWireError(&wireError{
			httpStatus: status,
			status:     envelope.Error.Status,
			reason:     reason,
			text:       envelope.Error.Message + string(responseBody),
		}, metadata)}
	}

	return wire.parseJSONTask(responseBody, resultKey, status)
}

func (wire *wireClient) roundTrip(
	ctx context.Context,
	method string,
	target string,
	version string,
	viaQuery bool,
	payload []byte,
) (int, []byte) {
	if viaQuery && version != "" {
		separator := "?"
		if strings.Contains(target, "?") {
			separator = "&"
		}
		target += separator + "A2A-Version=" + url.QueryEscape(version)
	}

	request, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if version != "" && !viaQuery {
		request.Header.Set("A2A-Version", version)
	}

	response, err := wire.http.Do(request)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	return response.StatusCode, body
}

func (wire *wireClient) parseJSONTask(raw json.RawMessage, resultKey string, httpStatus int) wireResult {
	var holder map[string]json.RawMessage
	gomega.Expect(json.Unmarshal(raw, &holder)).To(gomega.Succeed(), "response body: %s", raw)

	taskRaw := raw
	if resultKey != "" {
		var found bool
		taskRaw, found = holder[resultKey]
		gomega.Expect(found).To(gomega.BeTrue(), "response had no %q: %s", resultKey, raw)
	}

	var task map[string]any
	gomega.Expect(json.Unmarshal(taskRaw, &task)).To(gomega.Succeed())

	return wireResult{task: wireTaskFromJSON(task)}
}

func wireTaskFromJSON(task map[string]any) *wireTask {
	result := &wireTask{}
	result.id, _ = task["id"].(string)

	if statusMap, ok := task["status"].(map[string]any); ok {
		result.state, _ = statusMap["state"].(string)
		if message, ok := statusMap["message"].(map[string]any); ok {
			result.text = jsonMessageText(message)
		}
	}
	if history, ok := task["history"].([]any); ok {
		result.history = len(history)
	}

	for _, field := range []string{"generation", "createdAt", "updatedAt"} {
		if value, present := task[field]; present {
			result.fields11 = append(result.fields11, field)
			if field == "generation" {
				result.generation = jsonInt64(value)
			}
		}
	}
	if timeline, present := task["timeline"]; present {
		result.fields11 = append(result.fields11, "timeline")
		entries, _ := timeline.([]any)
		for _, entry := range entries {
			entryMap, _ := entry.(map[string]any)
			result.timelineGens = append(result.timelineGens, jsonInt64(entryMap["generation"]))
		}
	}

	if artifacts, ok := task["artifacts"].([]any); ok {
		result.artifacts = len(artifacts)
		seen := map[string]bool{}
		for _, artifact := range artifacts {
			artifactMap, _ := artifact.(map[string]any)
			for _, field := range []string{"startGeneration", "endGeneration", "role", "updatedAt"} {
				if _, present := artifactMap[field]; present && !seen[field] {
					seen[field] = true
					result.artifactFields11 = append(result.artifactFields11, field)
				}
			}
		}
	}

	return result
}

func jsonMessageText(message map[string]any) string {
	parts, _ := message["parts"].([]any)
	for _, part := range parts {
		partMap, _ := part.(map[string]any)
		if text, ok := partMap["text"].(string); ok {
			return text
		}
	}

	return ""
}

// jsonInt64 reads an int64 the way ProtoJSON writes it, as a string, and tolerates a number.
func jsonInt64(value any) int64 {
	switch typed := value.(type) {
	case string:
		parsed, _ := strconv.ParseInt(typed, 10, 64)
		return parsed
	case float64:
		return int64(typed)
	default:
		return 0
	}
}

// errorInfoFromJSON finds a google.rpc.ErrorInfo in the details array of a REST error or the data
// of a JSON-RPC one. Some servers put a string there instead, which has no reason to read.
func errorInfoFromJSON(raw json.RawMessage) (string, map[string]string) {
	var details []struct {
		Reason   string            `json:"reason"`
		Metadata map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &details); err != nil {
		return "", nil
	}

	for _, detail := range details {
		if detail.Reason != "" {
			return detail.Reason, detail.Metadata
		}
	}

	return "", nil
}

func classifyWireError(err *wireError, metadata map[string]string) *wireError {
	switch {
	case err.reason == wireReasonVersion || err.jsonRPCCode == jsonRPCVersionNotSupported:
		err.kind = wireErrorVersion
	case err.reason == wireReasonGeneration || err.jsonRPCCode == jsonRPCGenerationMismatch:
		err.kind = wireErrorGeneration
		expected, _ := strconv.ParseInt(metadata["expectedGeneration"], 10, 64)
		current, _ := strconv.ParseInt(metadata["currentGeneration"], 10, 64)
		err.mismatch = &wireMismatch{taskID: metadata["taskId"], expected: expected, current: current}
	case err.jsonRPCCode == jsonRPCInvalidParams || err.jsonRPCCode == jsonRPCParseError ||
		err.status == "INVALID_ARGUMENT":
		err.kind = wireErrorInvalid
	default:
		err.kind = wireErrorOther
	}

	return err
}

func (wire *wireClient) grpcContext(ctx context.Context, version string) context.Context {
	if version == "" {
		return ctx
	}

	return metadata.AppendToOutgoingContext(ctx, "a2a-version", version)
}

func (wire *wireClient) sendGRPC(ctx context.Context, request wireSend) wireResult {
	message := &a2apb.Message{
		MessageId: fmt.Sprintf("wire-%d", wireMessageCounter()),
		Role:      a2apb.Role_ROLE_USER,
		Parts:     []*a2apb.Part{{Content: &a2apb.Part_Text{Text: request.text}}},
		TaskId:    request.taskID,
		ContextId: request.contextID,
	}
	req := &a2apb.SendMessageRequest{Message: message}
	if request.guard != nil || request.taskView != "" {
		var unknown []byte
		if request.guard != nil {
			unknown = protowire.AppendTag(unknown, protoConfigIfGenerationMatch, protowire.VarintType)
			unknown = protowire.AppendVarint(unknown, uint64(*request.guard))
		}
		if request.taskView != "" {
			unknown = protowire.AppendTag(unknown, protoConfigTaskView, protowire.VarintType)
			unknown = protowire.AppendVarint(unknown, wireProtoView(request.taskView))
		}
		req.Configuration = &a2apb.SendMessageConfiguration{}
		req.Configuration.ProtoReflect().SetUnknown(unknown)
	}

	response, err := wire.grpc.SendMessage(wire.grpcContext(ctx, request.version), req)
	if err != nil {
		return wireResult{err: grpcWireError(err)}
	}
	task := response.GetTask()
	gomega.Expect(task).NotTo(gomega.BeNil(), "SendMessage returned no task")

	return wireResult{task: wireTaskFromProto(task)}
}

func (wire *wireClient) getGRPC(ctx context.Context, request wireGet) wireResult {
	req := &a2apb.GetTaskRequest{Id: request.taskID}
	if request.view != "" {
		var unknown []byte
		unknown = protowire.AppendTag(unknown, protoGetView, protowire.VarintType)
		unknown = protowire.AppendVarint(unknown, wireProtoView(request.view))
		req.ProtoReflect().SetUnknown(unknown)
	}

	task, err := wire.grpc.GetTask(wire.grpcContext(ctx, request.version), req)
	if err != nil {
		return wireResult{err: grpcWireError(err)}
	}

	return wireResult{task: wireTaskFromProto(task)}
}

func wireProtoView(view string) uint64 {
	if view == wireViewSummary {
		return protoTaskViewSummary
	}

	return protoTaskViewFull
}

func grpcWireError(err error) *wireError {
	st, ok := status.FromError(err)
	gomega.Expect(ok).To(gomega.BeTrue(), "not a gRPC status error: %v", err)

	wireErr := &wireError{status: grpcCodeName(st.Code()), text: st.Message()}
	var metadata map[string]string
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok {
			wireErr.reason = info.GetReason()
			metadata = info.GetMetadata()
			break
		}
	}

	return classifyWireError(wireErr, metadata)
}

func grpcCodeName(code codes.Code) string {
	var name strings.Builder
	for index, character := range code.String() {
		if index > 0 && unicode.IsUpper(character) {
			name.WriteByte('_')
		}
		name.WriteRune(unicode.ToUpper(character))
	}

	return name.String()
}

func wireTaskFromProto(task *a2apb.Task) *wireTask {
	result := &wireTask{
		id:        task.GetId(),
		state:     task.GetStatus().GetState().String(),
		history:   len(task.GetHistory()),
		artifacts: len(task.GetArtifacts()),
	}
	if message := task.GetStatus().GetMessage(); message != nil {
		for _, part := range message.GetParts() {
			if text := part.GetText(); text != "" {
				result.text = text
				break
			}
		}
	}

	unknown := task.ProtoReflect().GetUnknown()
	for len(unknown) > 0 {
		number, kind, length := protowire.ConsumeTag(unknown)
		gomega.Expect(length).To(gomega.BeNumerically(">", 0))
		unknown = unknown[length:]
		valueLength := protowire.ConsumeFieldValue(number, kind, unknown)
		gomega.Expect(valueLength).To(gomega.BeNumerically(">=", 0))
		value := unknown[:valueLength]
		unknown = unknown[valueLength:]

		switch number {
		case protoTaskGeneration:
			result.fields11 = append(result.fields11, "generation")
			result.generation = int64(consumeVarint(value))
		case protoTaskTimeline:
			result.fields11 = appendOnce(result.fields11, "timeline")
			entry, _ := protowire.ConsumeBytes(value)
			result.timelineGens = append(result.timelineGens, timelineEntryGeneration(entry))
		case protoTaskUpdatedAt:
			result.fields11 = append(result.fields11, "updatedAt")
		case protoTaskCreatedAt:
			result.fields11 = append(result.fields11, "createdAt")
		}
	}

	seen := map[string]bool{}
	for _, artifact := range task.GetArtifacts() {
		if len(artifact.ProtoReflect().GetUnknown()) > 0 && !seen["artifact"] {
			seen["artifact"] = true
			result.artifactFields11 = append(result.artifactFields11, "unknown")
		}
	}

	return result
}

func appendOnce(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}

	return append(values, value)
}

func consumeVarint(raw []byte) uint64 {
	value, length := protowire.ConsumeVarint(raw)
	gomega.Expect(length).To(gomega.BeNumerically(">", 0))

	return value
}

func timelineEntryGeneration(entry []byte) int64 {
	for len(entry) > 0 {
		number, kind, length := protowire.ConsumeTag(entry)
		entry = entry[length:]
		valueLength := protowire.ConsumeFieldValue(number, kind, entry)
		if number == protoTimelineGeneration && kind == protowire.VarintType {
			return int64(consumeVarint(entry[:valueLength]))
		}
		entry = entry[valueLength:]
	}

	return 0
}

// wireHarness is the wire client as a participant in the 1.1 behaviors.
type wireHarness struct{}

func (wireHarness) connect(ctx context.Context, target interopTarget) *wireClient {
	wire, err := newWireClient(ctx, target.baseURL, target.protocol)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	ginkgo.DeferCleanup(wire.close)

	return wire
}

func wireReport(target interopTarget, what string, detail string) {
	ginkgo.AddReportEntry(
		what,
		fmt.Sprintf("%s over %s: %s", target.serverLabel, target.protocol, detail),
	)
}

func expectCompleted(result wireResult, prefix string, kind string) *wireTask {
	gomega.Expect(result.err).To(gomega.BeNil(), "%s: %v", kind, result.err)
	gomega.Expect(result.task).NotTo(gomega.BeNil(), kind)
	gomega.Expect(result.task.state).To(gomega.Equal("TASK_STATE_COMPLETED"), kind)
	gomega.Expect(result.task.text).To(gomega.Equal(expectedServerText(prefix, requestText)), kind)

	return result.task
}

// expectRejectedVersion asserts a VersionNotSupportedError in the transport's own terms.
func expectRejectedVersion(result wireResult, target interopTarget, kind string) {
	gomega.Expect(result.err).NotTo(gomega.BeNil(), "%s: the request was accepted", kind)
	gomega.Expect(result.err.kind).To(gomega.Equal(wireErrorVersion), "%s: %v", kind, result.err)

	switch target.protocol {
	case transportJSONRPC:
		gomega.Expect(result.err.jsonRPCCode).To(gomega.Equal(jsonRPCVersionNotSupported), kind)
	case transportREST:
		gomega.Expect(result.err.httpStatus).To(gomega.Equal(http.StatusBadRequest), kind)
		gomega.Expect(result.err.status).To(gomega.Equal(target.enforcement.expectedRejectionStatus(target.protocol)), kind)
	case transportGRPC:
		gomega.Expect(result.err.status).To(gomega.Equal(target.enforcement.expectedRejectionStatus(target.protocol)), kind)
	}
}

func (harness wireHarness) AssertVersion(ctx context.Context, target interopTarget) {
	wire := harness.connect(ctx, target)

	if !target.enforcement.conformant() {
		wireReport(target, "known deviation", target.enforcement.reason)
	}

	for _, header := range []string{"", "1.0", "1.1", "1.2", "2.0"} {
		kind := fmt.Sprintf("A2A-Version %q", header)
		result := wire.send(ctx, wireSend{version: header, text: requestText})

		if !target.enforcement.accepts(target.serverVersions, header) {
			expectRejectedVersion(result, target, kind)
			continue
		}

		task := expectCompleted(result, target.serverPrefix, kind)
		if serves(target.serverVersions, header) {
			assertWireShape(task, header, kind)
		}
	}

	if target.protocol == transportGRPC || !target.enforcement.conformant() {
		return
	}

	// A conformant HTTP server also takes the version as a query parameter (spec 3.6.1).
	for _, header := range []string{"1.0", "1.1"} {
		kind := fmt.Sprintf("A2A-Version %q as a query parameter", header)
		result := wire.send(ctx, wireSend{version: header, viaQuery: true, text: requestText})
		if serves(target.serverVersions, header) {
			assertWireShape(expectCompleted(result, target.serverPrefix, kind), header, kind)
		} else {
			expectRejectedVersion(result, target, kind)
		}
	}
	expectRejectedVersion(wire.send(ctx, wireSend{version: "1.2", viaQuery: true, text: requestText}), target, "1.2 as a query parameter")
}

// assertWireShape checks that a task has the fields its version defines: the 1.1 fields for a
// 1.1 request and none of them for a 1.0 request, with the history either way.
func assertWireShape(task *wireTask, version string, kind string) {
	gomega.Expect(task.history).To(gomega.Equal(1), kind+": history")

	if version != a2aVersion11 {
		gomega.Expect(task.fields11).To(gomega.BeEmpty(), kind+": a 1.0 task carried 1.1 fields")
		gomega.Expect(task.artifactFields11).To(gomega.BeEmpty(), kind+": a 1.0 artifact carried 1.1 fields")
		return
	}

	gomega.Expect(task.fields11).To(gomega.ConsistOf("generation", "timeline", "createdAt", "updatedAt"), kind)
	gomega.Expect(task.generation).To(gomega.BeNumerically(">=", 2), kind+": generation")
	gomega.Expect(task.timelineGens).To(gomega.HaveLen(2), kind+": timeline")
	gomega.Expect(task.timelineGens[0]).To(gomega.BeNumerically("<", task.timelineGens[1]), kind+": timeline order")
	gomega.Expect(task.timelineGens[1]).To(gomega.Equal(task.generation), kind+": last timeline entry is the task generation")
}

func (harness wireHarness) AssertTaskExchange(ctx context.Context, target interopTarget) {
	wire := harness.connect(ctx, target)

	for _, version := range target.serverVersions {
		kind := "task exchange as " + version
		created := expectCompleted(wire.send(ctx, wireSend{version: version, text: requestText}), target.serverPrefix, kind)
		assertWireShape(created, version, kind)

		fetched := wire.get(ctx, wireGet{version: version, taskID: created.id})
		gomega.Expect(fetched.err).To(gomega.BeNil(), kind+": get")
		gomega.Expect(fetched.task.state).To(gomega.Equal("TASK_STATE_COMPLETED"), kind+": get")
		assertWireShape(fetched.task, version, kind+": get")
		gomega.Expect(fetched.task.generation).To(gomega.Equal(created.generation), kind+": get generation")
	}

	if !serves(target.serverVersions, a2aVersion11) {
		return
	}

	// An artifact carries its own 1.1 fields: the generations it spans, its role and update time.
	artifactTask := wire.send(ctx, wireSend{version: a2aVersion11, text: dataTypesRequestText})
	gomega.Expect(artifactTask.err).To(gomega.BeNil())
	gomega.Expect(artifactTask.task.artifacts).To(gomega.BeNumerically(">=", 1))
	gomega.Expect(artifactTask.task.artifactFields11).NotTo(gomega.BeEmpty(), "a 1.1 artifact carried no 1.1 fields")

	if serves(target.serverVersions, a2aVersion10) {
		oldTask := wire.send(ctx, wireSend{version: a2aVersion10, text: dataTypesRequestText})
		gomega.Expect(oldTask.err).To(gomega.BeNil())
		gomega.Expect(oldTask.task.artifacts).To(gomega.BeNumerically(">=", 1))
		gomega.Expect(oldTask.task.artifactFields11).To(gomega.BeEmpty(), "a 1.0 artifact carried 1.1 fields")
	}
}

func (harness wireHarness) AssertIfGenerationMatch(ctx context.Context, target interopTarget) {
	wire := harness.connect(ctx, target)

	if serves(target.serverVersions, a2aVersion11) {
		harness.assertGuardedFollowUps(ctx, wire, target)
	}
	if serves(target.serverVersions, a2aVersion10) {
		harness.assertGuardIsNotHonoredIn10(ctx, wire, target)
	}
}

func (wireHarness) startWaitingTask(ctx context.Context, wire *wireClient, version string, prefix string) *wireTask {
	waiting := wire.send(ctx, wireSend{version: version, text: multiTurnStartRequestText})
	gomega.Expect(waiting.err).To(gomega.BeNil(), "multi-turn start as %s", version)
	gomega.Expect(waiting.task.state).To(gomega.Equal("TASK_STATE_INPUT_REQUIRED"))
	gomega.Expect(waiting.task.text).To(gomega.Equal(fmt.Sprintf("%s server needs more input", prefix)))

	return waiting.task
}

func (harness wireHarness) assertGuardedFollowUps(ctx context.Context, wire *wireClient, target interopTarget) {
	waiting := harness.startWaitingTask(ctx, wire, a2aVersion11, target.serverPrefix)
	gomega.Expect(waiting.generation).To(gomega.BeNumerically(">=", 1))

	followUp := func(guard int64) wireResult {
		return wire.send(ctx, wireSend{
			version: a2aVersion11,
			text:    multiTurnContinueRequestText,
			taskID:  waiting.id,
			guard:   &guard,
		})
	}

	stale := waiting.generation + 100
	refused := followUp(stale)
	gomega.Expect(refused.err).NotTo(gomega.BeNil(), "a stale ifGenerationMatch was accepted")
	gomega.Expect(refused.err.kind).To(gomega.Equal(wireErrorGeneration), refused.err.String())
	gomega.Expect(refused.err.mismatch).To(gomega.Equal(&wireMismatch{
		taskID:   waiting.id,
		expected: stale,
		current:  waiting.generation,
	}))
	switch target.protocol {
	case transportJSONRPC:
		gomega.Expect(refused.err.jsonRPCCode).To(gomega.Equal(jsonRPCGenerationMismatch))
	case transportREST:
		gomega.Expect(refused.err.httpStatus).To(gomega.Equal(http.StatusConflict))
		gomega.Expect(refused.err.status).To(gomega.Equal("ABORTED"))
	case transportGRPC:
		gomega.Expect(refused.err.status).To(gomega.Equal("ABORTED"))
	}

	unchanged := wire.get(ctx, wireGet{version: a2aVersion11, taskID: waiting.id})
	gomega.Expect(unchanged.err).To(gomega.BeNil())
	gomega.Expect(unchanged.task.state).To(gomega.Equal("TASK_STATE_INPUT_REQUIRED"), "the refused guard changed the task")
	gomega.Expect(unchanged.task.generation).To(gomega.Equal(waiting.generation), "the refused guard changed the task")

	matched := followUp(waiting.generation)
	gomega.Expect(matched.err).To(gomega.BeNil(), "the matching ifGenerationMatch was refused: %v", matched.err)
	gomega.Expect(matched.task.state).To(gomega.Equal("TASK_STATE_COMPLETED"))
	gomega.Expect(matched.task.generation).To(gomega.BeNumerically(">", waiting.generation))

	// A message that creates a task has no generation to match, so the guard is ignored (3.2.2).
	guard := int64(12345)
	created := wire.send(ctx, wireSend{version: a2aVersion11, text: requestText, guard: &guard})
	expectCompleted(created, target.serverPrefix, "a new task with a guard")
}

// assertGuardIsNotHonoredIn10 sends the guard as a 1.0 caller. The 1.0 behavior is that a field
// 1.0 does not define has no effect: the server ignores it, or refuses the request as invalid. A
// generation mismatch would be the 1.1 behavior, and the task must not be touched by a refusal.
func (harness wireHarness) assertGuardIsNotHonoredIn10(ctx context.Context, wire *wireClient, target interopTarget) {
	waiting := harness.startWaitingTask(ctx, wire, a2aVersion10, target.serverPrefix)

	guard := int64(waiting.generation + 100)
	result := wire.send(ctx, wireSend{
		version: a2aVersion10,
		text:    multiTurnContinueRequestText,
		taskID:  waiting.id,
		guard:   &guard,
	})

	switch {
	case result.err == nil:
		gomega.Expect(result.task.state).To(gomega.Equal("TASK_STATE_COMPLETED"), "the guard was ignored, so the follow-up completes")
		gomega.Expect(result.task.fields11).To(gomega.BeEmpty())
		wireReport(target, "1.0 caller with ifGenerationMatch", "field ignored, follow-up completed")
	default:
		gomega.Expect(result.err.kind).To(gomega.Equal(wireErrorInvalid), "a 1.0 caller's guard must not be honored: %v", result.err)
		task := wire.get(ctx, wireGet{version: a2aVersion10, taskID: waiting.id})
		gomega.Expect(task.err).To(gomega.BeNil())
		gomega.Expect(task.task.state).To(gomega.Equal("TASK_STATE_INPUT_REQUIRED"), "the refused request changed the task")
		wireReport(target, "1.0 caller with ifGenerationMatch", "field refused as invalid: "+result.err.String())
	}
}

func (harness wireHarness) AssertTaskView(ctx context.Context, target interopTarget) {
	wire := harness.connect(ctx, target)

	if serves(target.serverVersions, a2aVersion11) {
		harness.assertViews(ctx, wire, target)
	}
	if serves(target.serverVersions, a2aVersion10) {
		harness.assertViewIsNotHonoredIn10(ctx, wire, target)
	}
}

func (wireHarness) assertViews(ctx context.Context, wire *wireClient, target interopTarget) {
	created := wire.send(ctx, wireSend{version: a2aVersion11, text: dataTypesRequestText})
	gomega.Expect(created.err).To(gomega.BeNil())
	task := created.task
	gomega.Expect(task.artifacts).To(gomega.BeNumerically(">=", 1))

	for _, view := range []string{"", wireViewFull} {
		full := wire.get(ctx, wireGet{version: a2aVersion11, taskID: task.id, view: view})
		gomega.Expect(full.err).To(gomega.BeNil(), "view %q", view)
		gomega.Expect(full.task.artifacts).To(gomega.Equal(task.artifacts), "view %q", view)
		gomega.Expect(full.task.history).To(gomega.Equal(task.history), "view %q", view)
		gomega.Expect(full.task.timelineGens).To(gomega.Equal(task.timelineGens), "view %q", view)
	}

	summary := wire.get(ctx, wireGet{version: a2aVersion11, taskID: task.id, view: wireViewSummary})
	gomega.Expect(summary.err).To(gomega.BeNil())
	gomega.Expect(summary.task.id).To(gomega.Equal(task.id))
	gomega.Expect(summary.task.state).To(gomega.Equal(task.state))
	gomega.Expect(summary.task.generation).To(gomega.Equal(task.generation))
	gomega.Expect(summary.task.artifacts).To(gomega.BeZero(), "a summary carried artifacts")
	gomega.Expect(summary.task.history).To(gomega.BeZero(), "a summary carried history")
	gomega.Expect(summary.task.timelineGens).To(gomega.BeEmpty(), "a summary carried a timeline")

	// taskView on a send shapes the task the send returns.
	sent := wire.send(ctx, wireSend{version: a2aVersion11, text: dataTypesRequestText, taskView: wireViewSummary})
	gomega.Expect(sent.err).To(gomega.BeNil())
	gomega.Expect(sent.task.artifacts).To(gomega.BeZero(), "a summary send carried artifacts")
	gomega.Expect(sent.task.history).To(gomega.BeZero(), "a summary send carried history")
	gomega.Expect(sent.task.timelineGens).To(gomega.BeEmpty(), "a summary send carried a timeline")

	if !serves(target.serverVersions, a2aVersion10) {
		return
	}

	// The same GetTask over 1.0 returns the whole 1.0 task: the view is a 1.1 field.
	oldView := wire.get(ctx, wireGet{version: a2aVersion10, taskID: task.id, view: wireViewSummary})
	if oldView.err == nil {
		gomega.Expect(oldView.task.artifacts).To(gomega.Equal(task.artifacts), "a 1.0 caller's view was honored")
		gomega.Expect(oldView.task.history).To(gomega.Equal(task.history), "a 1.0 caller's view was honored")
		gomega.Expect(oldView.task.fields11).To(gomega.BeEmpty())
	}
}

// assertViewIsNotHonoredIn10 asks a 1.0 server for a summary as a 1.0 caller. The 1.0 behavior is
// the whole task, or a refusal as invalid; a summary would be the 1.1 behavior.
func (wireHarness) assertViewIsNotHonoredIn10(ctx context.Context, wire *wireClient, target interopTarget) {
	if serves(target.serverVersions, a2aVersion11) {
		return
	}

	created := wire.send(ctx, wireSend{version: a2aVersion10, text: dataTypesRequestText})
	gomega.Expect(created.err).To(gomega.BeNil())
	task := created.task
	gomega.Expect(task.artifacts).To(gomega.BeNumerically(">=", 1))

	result := wire.get(ctx, wireGet{version: a2aVersion10, taskID: task.id, view: wireViewSummary})
	if result.err == nil {
		gomega.Expect(result.task.artifacts).To(gomega.Equal(task.artifacts), "a 1.0 server honored a view")
		gomega.Expect(result.task.history).To(gomega.Equal(task.history), "a 1.0 server honored a view")
		gomega.Expect(result.task.fields11).To(gomega.BeEmpty())
		wireReport(target, "1.0 caller with view", "field ignored, whole task returned")

		return
	}

	gomega.Expect(result.err.kind).To(gomega.Equal(wireErrorInvalid), "a 1.0 caller's view must not be honored: %v", result.err)
	wireReport(target, "1.0 caller with view", "field refused as invalid: "+result.err.String())
}
