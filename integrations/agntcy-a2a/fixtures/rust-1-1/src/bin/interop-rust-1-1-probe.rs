// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

// The A2A 1.1 client of the CSIT interop suite, built on the dev-1.1 crates. It runs the same
// scenarios as ../../rust/src/bin/interop-rust-probe.rs (a 1.1 client negotiates 1.0 with a 1.0
// peer) and adds the ones that need a 1.1 client: version negotiation, the task exchange,
// `ifGenerationMatch` and `view`. `--server-versions` names the A2A versions the peer serves, and
// the 1.1 scenarios expect the behaviour the peer's versions allow, nothing more.

use std::collections::HashMap;
use std::env;
use std::process;
use std::sync::Arc;
use std::time::Duration;

use a2a::*;
use a2a_client::A2AClientFactory;
use a2a_client::agent_card::AgentCardResolver;
use a2a_client::client::A2AClient;
use a2a_grpc::GrpcTransportFactory;
use futures::StreamExt;
use serde_json::{Value, json};
use tokio::time::sleep;

type Client = A2AClient<Box<dyn a2a_client::Transport>>;

const REQUEST_TEXT: &str = "ping";
const PENDING_REQUEST_TEXT: &str = "pending";
const MESSAGE_ONLY_REQUEST_TEXT: &str = "message-only";
const TASK_FAILURE_REQUEST_TEXT: &str = "task-failure";
const MULTI_TURN_START_REQUEST_TEXT: &str = "multi-turn start";
const MULTI_TURN_CONTINUE_REQUEST_TEXT: &str = "multi-turn continue";
const STREAMING_REQUEST_TEXT: &str = "streaming";
const LONG_RUNNING_REQUEST_TEXT: &str = "long-running";
const DATA_TYPES_REQUEST_TEXT: &str = "data-types";
const REQUEST_DATA_KIND: &str = "structured";
const REQUEST_DATA_SCOPE: &str = "interop";
const REQUEST_METADATA_KEY: &str = "csit";
const REQUEST_METADATA_VALUE: &str = "multipart";
const EXTENDED_CARD_SCHEME_ID: &str = "bearer_token";
const EXPECTED_SKILL_IDS: &[&str] = &[
    "message-only",
    "task-lifecycle",
    "task-failure",
    "task-cancel",
    "multi-turn",
    "streaming",
    "long-running",
    "data-types",
];

/// The A2A versions the peer serves, from `--server-versions`.
#[derive(Clone, Copy, Debug)]
struct Peer {
    serves_1_0: bool,
    serves_1_1: bool,
}

impl Peer {
    fn parse(value: &str) -> Result<Self, String> {
        let mut peer = Peer {
            serves_1_0: false,
            serves_1_1: false,
        };
        for version in value.split(',') {
            match A2AVersion::parse(version) {
                Some(A2AVersion::V1_0) => peer.serves_1_0 = true,
                Some(A2AVersion::V1_1) => peer.serves_1_1 = true,
                _ => return Err(format!("--server-versions: unknown A2A version {version:?}")),
            }
        }
        Ok(peer)
    }

    /// The version a client that speaks both negotiates with this peer.
    fn newest(self) -> A2AVersion {
        if self.serves_1_1 {
            A2AVersion::V1_1
        } else {
            A2AVersion::V1_0
        }
    }
}

struct Args {
    card_url: String,
    server_prefix: String,
    scenario: Scenario,
    peer: Peer,
    expect_push_supported: bool,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
enum Scenario {
    All,
    Core,
    TaskStreaming,
    TaskLifecycle,
    PushConfig,
    Parity,
    Version,
    TaskExchange,
    IfGenerationMatch,
    TaskView,
}

impl Scenario {
    fn parse(value: &str) -> Result<Self, String> {
        match value {
            "all" => Ok(Self::All),
            "core" => Ok(Self::Core),
            "task-streaming" => Ok(Self::TaskStreaming),
            "task-lifecycle" => Ok(Self::TaskLifecycle),
            "push-config" => Ok(Self::PushConfig),
            "parity" => Ok(Self::Parity),
            "version" => Ok(Self::Version),
            "task-exchange" => Ok(Self::TaskExchange),
            "if-generation-match" => Ok(Self::IfGenerationMatch),
            "task-view" => Ok(Self::TaskView),
            _ => Err(format!("--scenario: unknown scenario {value:?}")),
        }
    }

    fn runs_task_streaming(self) -> bool {
        matches!(self, Self::All | Self::Core | Self::TaskStreaming)
    }

    fn runs_task_lifecycle(self) -> bool {
        matches!(self, Self::All | Self::Core | Self::TaskLifecycle)
    }

    fn runs_push_config(self) -> bool {
        matches!(self, Self::All | Self::Core | Self::PushConfig)
    }

    fn runs_parity(self) -> bool {
        matches!(self, Self::All | Self::Parity)
    }

    fn as_str(self) -> &'static str {
        match self {
            Self::All => "all",
            Self::Core => "core",
            Self::TaskStreaming => "task-streaming",
            Self::TaskLifecycle => "task-lifecycle",
            Self::PushConfig => "push-config",
            Self::Parity => "parity",
            Self::Version => "version",
            Self::TaskExchange => "task-exchange",
            Self::IfGenerationMatch => "if-generation-match",
            Self::TaskView => "task-view",
        }
    }
}

fn parse_args() -> Result<Args, String> {
    let mut args = env::args().skip(1);
    let mut card_url = None;
    let mut server_prefix = None;
    let mut scenario = Scenario::All;
    let mut peer = Peer {
        serves_1_0: true,
        serves_1_1: false,
    };
    let mut expect_push_supported = false;

    while let Some(arg) = args.next() {
        let mut value = |name: &str| {
            args.next()
                .ok_or_else(|| format!("{name} requires a value"))
        };
        match arg.as_str() {
            "--card-url" => card_url = Some(value("--card-url")?),
            "--server-prefix" => server_prefix = Some(value("--server-prefix")?),
            "--scenario" => scenario = Scenario::parse(&value("--scenario")?)?,
            "--server-versions" => peer = Peer::parse(&value("--server-versions")?)?,
            "--expect-push-supported" => expect_push_supported = true,
            other => return Err(format!("unknown argument: {other}")),
        }
    }

    Ok(Args {
        card_url: card_url.ok_or_else(|| "missing --card-url".to_string())?,
        server_prefix: server_prefix.ok_or_else(|| "missing --server-prefix".to_string())?,
        scenario,
        peer,
        expect_push_supported,
    })
}

fn first_text(message: &Message) -> Result<String, String> {
    message
        .parts
        .iter()
        .find_map(Part::as_text)
        .map(ToString::to_string)
        .ok_or_else(|| "message contained no text parts".to_string())
}

fn assert_text(actual: String, expected: &str, kind: &str) -> Result<(), String> {
    if actual == expected {
        Ok(())
    } else {
        Err(format!(
            "unexpected {kind} response text: got {actual:?}, want {expected:?}"
        ))
    }
}

fn assert_state(actual: &TaskState, expected: TaskState, kind: &str) -> Result<(), String> {
    if *actual == expected {
        Ok(())
    } else {
        Err(format!(
            "unexpected {kind} task state: got {actual:?}, want {expected:?}"
        ))
    }
}

fn expect<T: PartialEq + std::fmt::Debug>(actual: T, expected: T, kind: &str) -> Result<(), String> {
    if actual == expected {
        Ok(())
    } else {
        Err(format!("unexpected {kind}: got {actual:?}, want {expected:?}"))
    }
}

fn assert_error_code<T>(
    result: Result<T, A2AError>,
    expected_code: i32,
    kind: &str,
) -> Result<(), String> {
    match result {
        Ok(_) => Err(format!(
            "expected {kind} to fail with code {expected_code}, but it succeeded"
        )),
        Err(error) if error.code == expected_code => Ok(()),
        Err(error) => Err(format!(
            "unexpected {kind} error code: got {}, want {} ({error})",
            error.code, expected_code
        )),
    }
}

fn assert_push_config(
    actual: &TaskPushNotificationConfig,
    task_id: &str,
    expected: &TaskPushNotificationConfig,
    kind: &str,
) -> Result<(), String> {
    if actual.task_id != task_id {
        return Err(format!(
            "unexpected {kind} task id: got {:?}, want {:?}",
            actual.task_id, task_id
        ));
    }

    if actual.url != expected.url
        || actual.id != expected.id
        || actual.token != expected.token
        || actual.authentication != expected.authentication
    {
        return Err(format!(
            "unexpected {kind} push config: got {actual:?}, want {expected:?}"
        ));
    }

    Ok(())
}

fn expected_response_text(server_prefix: &str, request_text: &str) -> String {
    format!("{server_prefix} server received: {request_text}")
}

fn expected_cancel_text(server_prefix: &str) -> String {
    format!("{server_prefix} server canceled task")
}

fn expected_scenario_text(server_prefix: &str, suffix: &str) -> String {
    format!("{server_prefix} server {suffix}")
}

fn request_with_payload(text: &str, return_immediately: bool) -> SendMessageRequest {
    request_with_payload_ids(text, return_immediately, None, None)
}

fn request_with_payload_ids(
    text: &str,
    return_immediately: bool,
    task_id: Option<String>,
    context_id: Option<String>,
) -> SendMessageRequest {
    let mut message = Message::new(
        Role::User,
        vec![
            Part::text(text),
            Part::data(json!({
                "kind": REQUEST_DATA_KIND,
                "scope": REQUEST_DATA_SCOPE,
            })),
        ],
    )
    .with_metadata(HashMap::from([(
        REQUEST_METADATA_KEY.to_string(),
        json!(REQUEST_METADATA_VALUE),
    )]));
    if let Some(task_id) = task_id {
        message = message.with_task_id(task_id);
    }
    if let Some(context_id) = context_id {
        message = message.with_context_id(context_id);
    }

    SendMessageRequest::new(message).with_configuration(
        SendMessageConfiguration::default().with_return_immediately(return_immediately),
    )
}

fn task_text(task: &Task) -> Result<String, String> {
    task.status
        .message
        .as_ref()
        .ok_or_else(|| "task response contained no message".to_string())
        .and_then(first_text)
}

fn task_from_response(response: SendMessageResponse, kind: &str) -> Result<Task, String> {
    match response {
        SendMessageResponse::Task(task) => Ok(task),
        _ => Err(format!("unexpected {kind} response type: not a Task")),
    }
}

fn message_from_response(response: SendMessageResponse, kind: &str) -> Result<Message, String> {
    match response {
        SendMessageResponse::Message(message) => Ok(message),
        _ => Err(format!("unexpected {kind} response type: not a Message")),
    }
}

fn stream_response_text(response: StreamResponse) -> Result<Option<String>, String> {
    match response {
        StreamResponse::Message(message) => first_text(&message).map(Some),
        StreamResponse::Task(task) => task_text(&task).map(Some),
        StreamResponse::StatusUpdate(update) => {
            update.status.message.as_ref().map(first_text).transpose()
        }
        _ => Ok(None),
    }
}

fn assert_message_payload(message: &Message, expected_text: &str, kind: &str) -> Result<(), String> {
    if message.parts.len() != 2 {
        return Err(format!(
            "{kind} message had {} parts, want 2",
            message.parts.len()
        ));
    }

    assert_text(first_text(message)?, expected_text, kind)?;

    let part_data = match &message.parts[1].content {
        PartContent::Data(value) => value,
        _ => {
            return Err(format!(
                "{kind} message second part was not a structured data part"
            ));
        }
    };
    let kind_value = part_data
        .get("kind")
        .and_then(Value::as_str)
        .ok_or_else(|| format!("{kind} message data part was missing kind"))?;
    let scope_value = part_data
        .get("scope")
        .and_then(Value::as_str)
        .ok_or_else(|| format!("{kind} message data part was missing scope"))?;

    if kind_value != REQUEST_DATA_KIND || scope_value != REQUEST_DATA_SCOPE {
        return Err(format!(
            "{kind} message data part mismatch: got kind={kind_value:?} scope={scope_value:?}"
        ));
    }

    let metadata = message
        .metadata
        .as_ref()
        .ok_or_else(|| format!("{kind} message was missing metadata"))?;
    let metadata_value = metadata
        .get(REQUEST_METADATA_KEY)
        .and_then(Value::as_str)
        .ok_or_else(|| format!("{kind} message metadata was missing {REQUEST_METADATA_KEY}"))?;

    if metadata_value != REQUEST_METADATA_VALUE {
        return Err(format!(
            "{kind} message metadata mismatch: got {metadata_value:?}, want {REQUEST_METADATA_VALUE:?}"
        ));
    }

    Ok(())
}

fn assert_task_history(task: &Task, expected_text: &str, kind: &str) -> Result<(), String> {
    assert_task_history_entries(task, &[expected_text], kind)
}

fn assert_task_history_entries(
    task: &Task,
    expected_texts: &[&str],
    kind: &str,
) -> Result<(), String> {
    let history = task
        .history
        .as_ref()
        .ok_or_else(|| format!("{kind} task did not include history"))?;
    if history.len() != expected_texts.len() {
        return Err(format!(
            "{kind} task history length mismatch: got {}, want {}",
            history.len(),
            expected_texts.len()
        ));
    }

    for (message, expected_text) in history.iter().zip(expected_texts.iter()) {
        assert_message_payload(message, expected_text, kind)?;
    }

    Ok(())
}

fn first_artifact_text(artifact: &Artifact) -> Result<String, String> {
    artifact
        .parts
        .iter()
        .find_map(Part::as_text)
        .map(ToString::to_string)
        .ok_or_else(|| "artifact contained no text parts".to_string())
}

fn assert_data_types_task(task: &Task, kind: &str) -> Result<(), String> {
    let artifacts = task
        .artifacts
        .as_ref()
        .ok_or_else(|| format!("{kind} task did not include artifacts"))?;
    if artifacts.len() != 1 {
        return Err(format!(
            "{kind} task artifact count mismatch: got {}, want 1",
            artifacts.len()
        ));
    }

    let artifact = &artifacts[0];
    if artifact.parts.len() != 3 {
        return Err(format!(
            "{kind} artifact part count mismatch: got {}, want 3",
            artifact.parts.len()
        ));
    }

    assert_text(first_artifact_text(artifact)?, "structured summary", kind)?;

    match &artifact.parts[1].content {
        PartContent::Data(value) => {
            if value.get("kind").and_then(Value::as_str) != Some("report") {
                return Err(format!("{kind} data-types artifact was missing kind=report"));
            }
            let items_matches = value
                .get("items")
                .map(|items| {
                    items.as_i64() == Some(2)
                        || items.as_u64() == Some(2)
                        || items.as_f64() == Some(2.0)
                })
                .unwrap_or(false);
            if !items_matches {
                return Err(format!("{kind} data-types artifact was missing items=2"));
            }
        }
        _ => return Err(format!("{kind} data-types artifact second part was not data")),
    }

    match &artifact.parts[2].content {
        PartContent::Url(url) => {
            if url != "https://example.invalid/diagram.svg" {
                return Err(format!("{kind} data-types artifact URL mismatch: got {url:?}"));
            }
        }
        _ => return Err(format!("{kind} data-types artifact third part was not a URL")),
    }

    if artifact.parts[2].media_type.as_deref() != Some("image/svg+xml") {
        return Err(format!("{kind} data-types artifact media type mismatch"));
    }
    if artifact.parts[2].filename.as_deref() != Some("diagram.svg") {
        return Err(format!("{kind} data-types artifact filename mismatch"));
    }

    Ok(())
}

fn assert_extended_card_metadata(card: &AgentCard, kind: &str) -> Result<(), String> {
    if card.capabilities.extended_agent_card != Some(true) {
        return Err(format!("{kind} card did not advertise extendedAgentCard support"));
    }
    if !card.description.contains("(extended)") {
        return Err(format!("{kind} card did not include extended description metadata"));
    }

    if let Some(schemes) = card.security_schemes.as_ref() {
        let scheme = schemes
            .get(EXTENDED_CARD_SCHEME_ID)
            .ok_or_else(|| format!("{kind} card did not include {EXTENDED_CARD_SCHEME_ID}"))?;

        match scheme {
            SecurityScheme::HttpAuth(http) => {
                if http.scheme != "Bearer" {
                    return Err(format!("{kind} bearer scheme mismatch: got {:?}", http.scheme));
                }
            }
            _ => return Err(format!("{kind} card security scheme was not HTTP auth")),
        }
    }

    for expected_skill in EXPECTED_SKILL_IDS {
        if !card.skills.iter().any(|skill| skill.id == *expected_skill) {
            return Err(format!("{kind} card was missing skill {expected_skill}"));
        }
    }

    Ok(())
}

async fn wait_for_task_state(
    client: &Client,
    task_id: &str,
    expected_state: TaskState,
    kind: &str,
) -> Result<Task, String> {
    for _ in 0..40 {
        let task = client
            .get_task(&GetTaskRequest::new(task_id))
            .await
            .map_err(|error| format!("{kind} get_task failed: {error}"))?;

        if task.status.state == expected_state {
            return Ok(task);
        }

        sleep(Duration::from_millis(50)).await;
    }

    Err(format!("timed out waiting for {kind} to reach state {expected_state:?}"))
}

/// A client for `card`, with the factory's version bounds if given.
async fn build_client(
    card: &AgentCard,
    minimum: Option<A2AVersion>,
    maximum: Option<A2AVersion>,
) -> Result<Client, A2AError> {
    let mut builder = A2AClientFactory::builder()
        .register(Arc::new(GrpcTransportFactory::new()))
        .preferred_bindings(vec![
            TRANSPORT_PROTOCOL_GRPC.to_string(),
            TRANSPORT_PROTOCOL_JSONRPC.to_string(),
            TRANSPORT_PROTOCOL_HTTP_JSON.to_string(),
        ]);
    if let Some(minimum) = minimum {
        builder = builder.minimum_version(minimum);
    }
    if let Some(maximum) = maximum {
        builder = builder.maximum_version(maximum);
    }
    builder.build().create_from_card(card).await
}

async fn send_ping(client: &Client, server_prefix: &str, kind: &str) -> Result<Task, String> {
    let task = task_from_response(
        client
            .send_message(&request_with_payload(REQUEST_TEXT, false))
            .await
            .map_err(|error| format!("{kind} request failed: {error}"))?,
        kind,
    )?;
    assert_state(&task.status.state, TaskState::Completed, kind)?;
    assert_text(
        task_text(&task)?,
        &expected_response_text(server_prefix, REQUEST_TEXT),
        kind,
    )?;
    assert_task_history(&task, REQUEST_TEXT, kind)?;
    Ok(task)
}

/// A task from a 1.0 exchange carries none of what 1.1 added (spec 3.2.7, 3.2.8). A 1.0 server
/// sends none of it, and a 1.1 server leaves it off for a caller that speaks 1.0.
fn assert_task_is_1_0(task: &Task, kind: &str) -> Result<(), String> {
    expect(task.generation.unwrap_or(0), 0, &format!("{kind} generation"))?;
    if task.timeline.as_ref().is_some_and(|timeline| !timeline.is_empty()) {
        return Err(format!("{kind} task carried a timeline in a 1.0 exchange"));
    }
    if task.created_at.is_some() || task.updated_at.is_some() {
        return Err(format!("{kind} task carried createdAt/updatedAt in a 1.0 exchange"));
    }
    for artifact in task.artifacts.iter().flatten() {
        if artifact.role.is_some()
            || artifact.start_generation.is_some()
            || artifact.end_generation.is_some()
            || artifact.updated_at.is_some()
        {
            return Err(format!(
                "{kind} artifact {} carried 1.1 fields in a 1.0 exchange",
                artifact.artifact_id
            ));
        }
    }
    Ok(())
}

/// A task from a 1.1 exchange has a generation of at least 1, the times, and a timeline of the
/// client's message and the agent's statuses in generation order, ending at or before the task's
/// own generation (spec 3.2.7, 3.2.8).
fn assert_task_is_1_1(
    task: &Task,
    request_text: &str,
    final_state: TaskState,
    kind: &str,
) -> Result<u64, String> {
    let generation = task
        .generation
        .filter(|generation| *generation >= 1)
        .ok_or_else(|| format!("{kind} task had no generation of at least 1: {:?}", task.generation))?;
    if task.created_at.is_none() || task.updated_at.is_none() {
        return Err(format!("{kind} task was missing createdAt or updatedAt"));
    }
    let timeline = task
        .timeline
        .as_ref()
        .filter(|timeline| !timeline.is_empty())
        .ok_or_else(|| format!("{kind} task had no timeline"))?;

    let mut previous = 0;
    for entry in timeline {
        let entry_generation = entry
            .generation
            .ok_or_else(|| format!("{kind} timeline entry had no generation"))?;
        if entry_generation <= previous {
            return Err(format!(
                "{kind} timeline generations did not increase: {entry_generation} after {previous}"
            ));
        }
        if entry.timestamp.is_none() {
            return Err(format!("{kind} timeline entry {entry_generation} had no timestamp"));
        }
        previous = entry_generation;
    }
    if previous > generation {
        return Err(format!(
            "{kind} timeline ends at generation {previous}, after the task's {generation}"
        ));
    }

    match &timeline[0].entry {
        TimelineEntryKind::Message(message) => {
            assert_text(first_text(message)?, request_text, &format!("{kind} first timeline entry"))?
        }
        _ => return Err(format!("{kind} timeline did not start with the client's message")),
    }
    match &timeline[timeline.len() - 1].entry {
        TimelineEntryKind::Status(status) => {
            assert_state(&status.state, final_state, &format!("{kind} last timeline entry"))?
        }
        _ => return Err(format!("{kind} timeline did not end with the agent's status")),
    }

    // Servers that also serve 1.0 keep `history` for the readers of it.
    assert_task_history(task, request_text, kind)?;
    Ok(generation as u64)
}

/// The generations of the events of a stream, in order.
fn event_generation(event: &StreamResponse) -> Option<i64> {
    match event {
        StreamResponse::Task(task) => task.generation,
        StreamResponse::StatusUpdate(update) => update.generation,
        StreamResponse::ArtifactUpdate(update) => update.generation,
        StreamResponse::MessageUpdate(update) => update.generation,
        _ => None,
    }
}

async fn scenario_version(args: &Args, card: &AgentCard) -> Result<(), String> {
    let peer = args.peer;
    let prefix = &args.server_prefix;

    // What the card negotiates when the client speaks both versions.
    let client = build_client(card, None, None)
        .await
        .map_err(|error| format!("client creation failed: {error}"))?;
    expect(client.version(), peer.newest(), "negotiated version")?;
    let task = send_ping(&client, prefix, "negotiated call").await?;
    if client.version() == A2AVersion::V1_1 {
        assert_task_is_1_1(&task, REQUEST_TEXT, TaskState::Completed, "negotiated call")?;
    } else {
        assert_task_is_1_0(&task, "negotiated call")?;
    }

    // A client that refuses 1.0 (spec 3.6.3) is refused by a card with no 1.1 interface.
    let minimum = build_client(card, Some(A2AVersion::V1_1), None).await;
    if peer.serves_1_1 {
        let client = minimum.map_err(|error| format!("minimum 1.1 client failed: {error}"))?;
        expect(client.version(), A2AVersion::V1_1, "minimum 1.1 version")?;
    } else {
        assert_error_code(
            minimum.map(|_| ()),
            error_code::VERSION_NOT_SUPPORTED,
            "minimum 1.1 client against a card with no 1.1 interface",
        )?;
    }

    // A client that stops at 1.0 uses the 1.0 interface, and gets 1.0 back.
    let maximum = build_client(card, None, Some(A2AVersion::V1_0)).await;
    if peer.serves_1_0 {
        let client = maximum.map_err(|error| format!("maximum 1.0 client failed: {error}"))?;
        expect(client.version(), A2AVersion::V1_0, "maximum 1.0 version")?;
        let task = send_ping(&client, prefix, "maximum 1.0 call").await?;
        assert_task_is_1_0(&task, "maximum 1.0 call")?;
    } else {
        assert_error_code(
            maximum.map(|_| ()),
            error_code::VERSION_NOT_SUPPORTED,
            "maximum 1.0 client against a card with no 1.0 interface",
        )?;
    }

    // A call that goes out as 1.0 to a peer that serves only 1.1 is refused by the peer.
    if !peer.serves_1_0 {
        let forced = build_client(card, None, None)
            .await
            .map_err(|error| format!("client creation failed: {error}"))?
            .with_version(A2AVersion::V1_0);
        assert_error_code(
            forced.send_message(&request_with_payload(REQUEST_TEXT, false)).await,
            error_code::VERSION_NOT_SUPPORTED,
            "1.0 call to a server that serves only 1.1",
        )?;
    }

    Ok(())
}

async fn scenario_task_exchange(args: &Args, card: &AgentCard) -> Result<(), String> {
    let client = build_client(card, None, None)
        .await
        .map_err(|error| format!("client creation failed: {error}"))?;
    let prefix = &args.server_prefix;
    let is_1_1 = client.version() == A2AVersion::V1_1;
    let check = |task: &Task, text: &str, kind: &str| {
        if is_1_1 {
            assert_task_is_1_1(task, text, TaskState::Completed, kind).map(|_| ())
        } else {
            assert_task_is_1_0(task, kind)
        }
    };

    let sent = send_ping(&client, prefix, "send").await?;
    check(&sent, REQUEST_TEXT, "send")?;
    let fetched = client
        .get_task(&GetTaskRequest::new(sent.id.clone()))
        .await
        .map_err(|error| format!("get_task failed: {error}"))?;
    check(&fetched, REQUEST_TEXT, "get_task")?;
    if is_1_1 {
        expect(fetched.generation, sent.generation, "get_task generation")?;
    }

    // The artifacts of a 1.1 task say when they appeared.
    let data_types = task_from_response(
        client
            .send_message(&request_with_payload(DATA_TYPES_REQUEST_TEXT, false))
            .await
            .map_err(|error| format!("data-types request failed: {error}"))?,
        "data-types",
    )?;
    assert_data_types_task(&data_types, "data-types")?;
    if is_1_1 {
        let generation = data_types.generation.unwrap_or(0);
        for artifact in data_types.artifacts.iter().flatten() {
            let (start, end) = (artifact.start_generation, artifact.end_generation);
            if !start.is_some_and(|start| (1..=generation).contains(&start))
                || !end.is_some_and(|end| start <= Some(end) && end <= generation)
                || artifact.updated_at.is_none()
            {
                return Err(format!(
                    "data-types artifact generations {start:?}..{end:?} were not within the task's {generation}"
                ));
            }
        }
    } else {
        assert_task_is_1_0(&data_types, "data-types")?;
    }

    // The events of a stream carry the generation after each change, once per change.
    let mut stream = client
        .send_streaming_message(&request_with_payload(STREAMING_REQUEST_TEXT, false))
        .await
        .map_err(|error| format!("streaming request failed: {error}"))?;
    let mut generations = Vec::new();
    let mut events = 0;
    while let Some(event) = stream.next().await {
        let event = event.map_err(|error| format!("streaming event failed: {error}"))?;
        events += 1;
        generations.push(event_generation(&event));
    }
    if events < 4 {
        return Err(format!("stream carried {events} events, want at least 4"));
    }
    if is_1_1 {
        let mut previous = 0;
        for generation in &generations {
            let generation = generation.ok_or("a 1.1 stream event had no generation")?;
            if generation <= previous {
                return Err(format!(
                    "stream generations did not increase: {generation} after {previous} in {generations:?}"
                ));
            }
            previous = generation;
        }
    } else if generations.iter().any(|generation| generation.unwrap_or(0) != 0) {
        return Err(format!("a 1.0 stream carried generations: {generations:?}"));
    }

    Ok(())
}

async fn scenario_if_generation_match(args: &Args, card: &AgentCard) -> Result<(), String> {
    let client = build_client(card, None, None)
        .await
        .map_err(|error| format!("client creation failed: {error}"))?;
    let prefix = &args.server_prefix;

    let waiting = task_from_response(
        client
            .send_message(&request_with_payload(MULTI_TURN_START_REQUEST_TEXT, false))
            .await
            .map_err(|error| format!("multi-turn start failed: {error}"))?,
        "multi-turn start",
    )?;
    assert_state(&waiting.status.state, TaskState::InputRequired, "multi-turn start")?;

    let guarded = |generation: i64| {
        let mut request = request_with_payload_ids(
            MULTI_TURN_CONTINUE_REQUEST_TEXT,
            false,
            Some(waiting.id.clone()),
            Some(waiting.context_id.clone()),
        );
        if let Some(configuration) = request.configuration.as_mut() {
            configuration.if_generation_match = Some(generation);
        }
        request
    };

    if client.version() == A2AVersion::V1_1 {
        let current = waiting.generation.filter(|g| *g >= 1).ok_or("the waiting task had no generation")?;

        // A follow-up that names another generation is refused, and changes nothing.
        let stale = current + 100;
        let error = client
            .send_message(&guarded(stale))
            .await
            .err()
            .ok_or("a message with a stale ifGenerationMatch was accepted")?;
        expect(error.code, error_code::TASK_GENERATION_MISMATCH, "stale guard error code")?;
        let mismatch = error
            .generation_mismatch()
            .ok_or_else(|| format!("the mismatch error carried no generations: {error:?}"))?;
        expect((mismatch.expected, mismatch.current), (stale, current), "mismatch generations")?;
        expect(mismatch.task_id.as_deref(), Some(waiting.id.as_str()), "mismatch task id")?;

        let unchanged = client
            .get_task(&GetTaskRequest::new(waiting.id.clone()))
            .await
            .map_err(|error| format!("get_task after the refused guard failed: {error}"))?;
        assert_state(&unchanged.status.state, TaskState::InputRequired, "task after the refused guard")?;
        expect(unchanged.generation, Some(current), "task generation after the refused guard")?;
        assert_task_history(&unchanged, MULTI_TURN_START_REQUEST_TEXT, "task after the refused guard")?;

        // The matching generation goes through.
        let completed = task_from_response(
            client
                .send_message(&guarded(current))
                .await
                .map_err(|error| format!("guarded follow-up failed: {error}"))?,
            "guarded follow-up",
        )?;
        assert_state(&completed.status.state, TaskState::Completed, "guarded follow-up")?;
        assert_text(
            task_text(&completed)?,
            &expected_scenario_text(prefix, "multi-turn completed"),
            "guarded follow-up",
        )?;
        if completed.generation.unwrap_or(0) <= current {
            return Err(format!(
                "generation did not advance past {current}: {:?}",
                completed.generation
            ));
        }

        // A message that creates a task has no generation to match, and the guard is ignored
        // (spec 3.2.2).
        let mut new_task = request_with_payload(REQUEST_TEXT, false);
        if let Some(configuration) = new_task.configuration.as_mut() {
            configuration.if_generation_match = Some(12345);
        }
        let created = task_from_response(
            client
                .send_message(&new_task)
                .await
                .map_err(|error| format!("a new task with an ifGenerationMatch failed: {error}"))?,
            "new task with a guard",
        )?;
        assert_state(&created.status.state, TaskState::Completed, "new task with a guard")?;
    } else {
        // A call that goes out as 1.0 cannot carry the guard, and a request that writes in 1.1 is
        // refused rather than sent without it (client guide, "The fields of 1.1").
        assert_error_code(
            client.send_message(&guarded(1)).await,
            error_code::UNSUPPORTED_OPERATION,
            "ifGenerationMatch from a client that speaks 1.0",
        )?;
        let unchanged = client
            .get_task(&GetTaskRequest::new(waiting.id.clone()))
            .await
            .map_err(|error| format!("get_task after the refused guard failed: {error}"))?;
        assert_state(&unchanged.status.state, TaskState::InputRequired, "task after the refused guard")?;
        assert_task_history(&unchanged, MULTI_TURN_START_REQUEST_TEXT, "task after the refused guard")?;
    }

    // A 1.1 client held to 1.0 by the card's own 1.0 interface refuses the guard the same way.
    if client.version() == A2AVersion::V1_1 && args.peer.serves_1_0 {
        let downgraded = build_client(card, None, Some(A2AVersion::V1_0))
            .await
            .map_err(|error| format!("maximum 1.0 client failed: {error}"))?;
        let again = task_from_response(
            downgraded
                .send_message(&request_with_payload(MULTI_TURN_START_REQUEST_TEXT, false))
                .await
                .map_err(|error| format!("multi-turn start over 1.0 failed: {error}"))?,
            "multi-turn start over 1.0",
        )?;
        let mut request = request_with_payload_ids(
            MULTI_TURN_CONTINUE_REQUEST_TEXT,
            false,
            Some(again.id.clone()),
            Some(again.context_id.clone()),
        );
        if let Some(configuration) = request.configuration.as_mut() {
            configuration.if_generation_match = Some(1);
        }
        assert_error_code(
            downgraded.send_message(&request).await,
            error_code::UNSUPPORTED_OPERATION,
            "ifGenerationMatch over a 1.0 interface",
        )?;
    }

    Ok(())
}

fn assert_summary(task: &Task, kind: &str) -> Result<(), String> {
    if task.artifacts.is_some() || task.history.is_some() || task.timeline.is_some() {
        return Err(format!(
            "{kind} task was not a summary: artifacts={} history={} timeline={}",
            task.artifacts.is_some(),
            task.history.is_some(),
            task.timeline.is_some()
        ));
    }
    Ok(())
}

fn assert_full(task: &Task, expect_timeline: bool, kind: &str) -> Result<(), String> {
    assert_data_types_task(task, kind)?;
    assert_task_history(task, DATA_TYPES_REQUEST_TEXT, kind)?;
    if expect_timeline && task.timeline.as_ref().is_none_or(|timeline| timeline.is_empty()) {
        return Err(format!("{kind} full task had no timeline"));
    }
    Ok(())
}

async fn scenario_task_view(args: &Args, card: &AgentCard) -> Result<(), String> {
    let client = build_client(card, None, None)
        .await
        .map_err(|error| format!("client creation failed: {error}"))?;
    let is_1_1 = client.version() == A2AVersion::V1_1;

    let created = task_from_response(
        client
            .send_message(&request_with_payload(DATA_TYPES_REQUEST_TEXT, false))
            .await
            .map_err(|error| format!("data-types request failed: {error}"))?,
        "data-types",
    )?;
    assert_state(&created.status.state, TaskState::Completed, "data-types")?;
    assert_text(
        task_text(&created)?,
        &expected_scenario_text(&args.server_prefix, "data-types ready"),
        "data-types",
    )?;
    assert_full(&created, is_1_1, "data-types")?;

    let get = |view: Option<TaskView>| {
        let mut request = GetTaskRequest::new(created.id.clone());
        if let Some(view) = view {
            request = request.with_view(view);
        }
        let client = &client;
        async move {
            client
                .get_task(&request)
                .await
                .map_err(|error| format!("get_task with view {view:?} failed: {error}"))
        }
    };

    // No view is the full task. A summary leaves out artifacts, history and timeline (spec
    // 3.2.9), but not the task's identity, status or generation.
    assert_full(&get(None).await?, is_1_1, "get_task without a view")?;
    assert_full(&get(Some(TaskView::Full)).await?, is_1_1, "get_task full view")?;
    let summary = get(Some(TaskView::Summary)).await?;
    if is_1_1 {
        assert_summary(&summary, "get_task summary view")?;
        expect(summary.id.clone(), created.id.clone(), "summary task id")?;
        assert_state(&summary.status.state, TaskState::Completed, "summary task")?;
        expect(summary.generation, created.generation, "summary task generation")?;
    } else {
        // A call that goes out as 1.0 leaves the view off, so the peer answers a 1.0 request.
        assert_full(&summary, false, "get_task view from a client that speaks 1.0")?;
    }

    // ListTasks takes the same view. Without one a listed task has no artifacts and no
    // timeline, as before 1.1.
    let list = |view: Option<TaskView>| {
        let mut request = ListTasksRequest::default().with_context_id(created.context_id.clone());
        if let Some(view) = view {
            request = request.with_view(view);
        }
        let client = &client;
        let id = created.id.clone();
        async move {
            let page = client
                .list_tasks(&request)
                .await
                .map_err(|error| format!("list_tasks with view {view:?} failed: {error}"))?;
            page.tasks
                .into_iter()
                .find(|task| task.id == id)
                .ok_or_else(|| format!("list_tasks with view {view:?} did not list the task"))
        }
    };
    let listed_summary = list(Some(TaskView::Summary)).await?;
    if is_1_1 {
        assert_summary(&listed_summary, "list_tasks summary view")?;
        let listed_full = list(Some(TaskView::Full)).await?;
        assert_data_types_task(&listed_full, "list_tasks full view")?;
    } else {
        // 1.0 lists no artifacts unless asked, and no summary exists to ask for.
        if listed_summary.timeline.is_some() {
            return Err("list_tasks from a client that speaks 1.0 returned a timeline".to_string());
        }
    }

    // `taskView` on a send shapes the task the send returns.
    let mut request = request_with_payload(DATA_TYPES_REQUEST_TEXT, false);
    if let Some(configuration) = request.configuration.as_mut() {
        configuration.task_view = Some(TaskView::Summary);
    }
    let sent = task_from_response(
        client
            .send_message(&request)
            .await
            .map_err(|error| format!("send with a task view failed: {error}"))?,
        "send with a task view",
    )?;
    assert_state(&sent.status.state, TaskState::Completed, "send with a task view")?;
    if is_1_1 {
        assert_summary(&sent, "send with a summary task view")?;
    } else {
        assert_full(&sent, false, "send with a task view from a client that speaks 1.0")?;
    }

    Ok(())
}

async fn run(args: Args) -> Result<(), String> {
    let resolver = AgentCardResolver::new(None);
    let card = resolver
        .resolve(&args.card_url)
        .await
        .map_err(|error| format!("agent card resolution failed: {error}"))?;

    match args.scenario {
        Scenario::Version => scenario_version(&args, &card).await?,
        Scenario::TaskExchange => scenario_task_exchange(&args, &card).await?,
        Scenario::IfGenerationMatch => scenario_if_generation_match(&args, &card).await?,
        Scenario::TaskView => scenario_task_view(&args, &card).await?,
        _ => run_shared(&args, &card).await?,
    }

    let protocol = card
        .supported_interfaces
        .first()
        .map(|iface| iface.protocol_binding.clone())
        .unwrap_or_else(|| "unknown".to_string());
    println!(
        "validated {} {} {} against {}",
        args.server_prefix,
        protocol,
        args.scenario.as_str(),
        args.card_url
    );
    Ok(())
}

/// The scenarios every pair of the matrix runs, as the 1.0 probe runs them.
async fn run_shared(args: &Args, card: &AgentCard) -> Result<(), String> {
    let client = build_client(card, None, None)
        .await
        .map_err(|error| format!("client creation failed: {error}"))?;

    let expected_ping_text = expected_response_text(&args.server_prefix, REQUEST_TEXT);
    let expected_pending_text = expected_response_text(&args.server_prefix, PENDING_REQUEST_TEXT);
    let expected_cancel_text = expected_cancel_text(&args.server_prefix);
    let expected_message_only_text = expected_scenario_text(&args.server_prefix, "message-only response");
    let expected_failed_text = expected_scenario_text(&args.server_prefix, "failed task");
    let expected_input_required_text = expected_scenario_text(&args.server_prefix, "needs more input");
    let expected_multi_turn_complete_text = expected_scenario_text(&args.server_prefix, "multi-turn completed");
    let expected_streaming_start_text = expected_scenario_text(&args.server_prefix, "streaming started");
    let expected_streaming_complete_text = expected_scenario_text(&args.server_prefix, "streaming complete");
    let expected_long_running_start_text = expected_scenario_text(&args.server_prefix, "long-running started");
    let expected_long_running_complete_text = expected_scenario_text(&args.server_prefix, "long-running complete");
    let expected_data_types_text = expected_scenario_text(&args.server_prefix, "data-types ready");

    if args.scenario.runs_task_streaming() {
        let request = request_with_payload(REQUEST_TEXT, false);

        let completed_task = task_from_response(
            client
                .send_message(&request)
                .await
                .map_err(|error| format!("unary request failed: {error}"))?,
            "unary",
        )?;
        assert_state(&completed_task.status.state, TaskState::Completed, "unary")?;
        assert_text(task_text(&completed_task)?, &expected_ping_text, "unary")?;
        assert_task_history(&completed_task, REQUEST_TEXT, "unary")?;

        let mut stream = client
            .send_streaming_message(&request)
            .await
            .map_err(|error| format!("streaming request failed: {error}"))?;

        let streaming_text = loop {
            match stream.next().await {
                Some(Ok(event)) => match stream_response_text(event)? {
                    Some(text) => break text,
                    None => continue,
                },
                Some(Err(error)) => {
                    return Err(format!("streaming event failed: {error}"));
                }
                None => {
                    return Err("stream completed without a terminal response event".to_string());
                }
            }
        };
        assert_text(streaming_text, &expected_ping_text, "streaming")?;
    }

    if args.scenario.runs_task_lifecycle() {
        let completed_task = send_ping(&client, &args.server_prefix, "task lifecycle setup").await?;

        let fetched_task = client
            .get_task(&GetTaskRequest::new(completed_task.id.clone()).with_history_length(1))
            .await
            .map_err(|error| format!("get_task failed: {error}"))?;
        assert_state(&fetched_task.status.state, TaskState::Completed, "get_task")?;
        assert_text(task_text(&fetched_task)?, &expected_ping_text, "get_task")?;
        assert_task_history(&fetched_task, REQUEST_TEXT, "get_task")?;

        let listed_tasks = client
            .list_tasks(&ListTasksRequest::default().with_context_id(completed_task.context_id.clone()))
            .await
            .map_err(|error| format!("list_tasks failed: {error}"))?;
        if !listed_tasks
            .tasks
            .iter()
            .any(|task| task.id == completed_task.id)
        {
            return Err(format!(
                "list_tasks did not include expected task {}",
                completed_task.id
            ));
        }

        let pending_task = task_from_response(
            client
                .send_message(&request_with_payload(PENDING_REQUEST_TEXT, true))
                .await
                .map_err(|error| format!("pending unary request failed: {error}"))?,
            "pending unary",
        )?;
        assert_state(&pending_task.status.state, TaskState::Working, "pending unary")?;
        assert_text(task_text(&pending_task)?, &expected_pending_text, "pending unary")?;

        let canceled_task = client
            .cancel_task(&CancelTaskRequest::new(pending_task.id.clone()))
            .await
            .map_err(|error| format!("cancel_task failed: {error}"))?;
        assert_state(&canceled_task.status.state, TaskState::Canceled, "cancel_task")?;
        assert_text(task_text(&canceled_task)?, &expected_cancel_text, "cancel_task")?;

        let fetched_canceled_task = client
            .get_task(&GetTaskRequest::new(pending_task.id.clone()))
            .await
            .map_err(|error| format!("get_task after cancel failed: {error}"))?;
        assert_state(
            &fetched_canceled_task.status.state,
            TaskState::Canceled,
            "get_task after cancel",
        )?;
        assert_text(
            task_text(&fetched_canceled_task)?,
            &expected_cancel_text,
            "get_task after cancel",
        )?;

        assert_error_code(
            client.get_task(&GetTaskRequest::new(new_task_id())).await,
            error_code::TASK_NOT_FOUND,
            "get missing task",
        )?;
        assert_error_code(
            client.cancel_task(&CancelTaskRequest::new(completed_task.id.clone())).await,
            error_code::TASK_NOT_CANCELABLE,
            "cancel completed task",
        )?;
    }

    if args.scenario.runs_push_config() {
        let completed_task = send_ping(&client, &args.server_prefix, "push-config setup").await?;

        if args.expect_push_supported {
            let push_config = TaskPushNotificationConfig::new(
                completed_task.id.clone(),
                "https://example.invalid/webhook",
            )
            .with_id("interop-config")
            .with_token("interop-token")
            .with_authentication(
                AuthenticationInfo::new("Bearer").with_credentials("interop-credential"),
            );

            let created_push_config = client
                .create_push_config(&push_config)
                .await
                .map_err(|error| format!("create_push_config failed: {error}"))?;
            assert_push_config(&created_push_config, &completed_task.id, &push_config, "create_push_config")?;

            let fetched_push_config = client
                .get_push_config(&GetTaskPushNotificationConfigRequest::new(
                    completed_task.id.clone(),
                    "interop-config",
                ))
                .await
                .map_err(|error| format!("get_push_config failed: {error}"))?;
            assert_push_config(&fetched_push_config, &completed_task.id, &push_config, "get_push_config")?;

            let listed_push_configs = client
                .list_push_configs(&ListTaskPushNotificationConfigsRequest::new(completed_task.id.clone()))
                .await
                .map_err(|error| format!("list_push_configs failed: {error}"))?;
            if listed_push_configs.configs.len() != 1 {
                return Err(format!(
                    "unexpected list_push_configs result count: got {}, want 1",
                    listed_push_configs.configs.len()
                ));
            }
            assert_push_config(
                &listed_push_configs.configs[0],
                &completed_task.id,
                &push_config,
                "list_push_configs",
            )?;

            client
                .delete_push_config(&DeleteTaskPushNotificationConfigRequest::new(
                    completed_task.id.clone(),
                    "interop-config",
                ))
                .await
                .map_err(|error| format!("delete_push_config failed: {error}"))?;

            let listed_after_delete = client
                .list_push_configs(&ListTaskPushNotificationConfigsRequest::new(completed_task.id.clone()))
                .await
                .map_err(|error| format!("list_push_configs after delete failed: {error}"))?;
            if !listed_after_delete.configs.is_empty() {
                return Err(format!(
                    "expected list_push_configs after delete to be empty, got {:?}",
                    listed_after_delete.configs
                ));
            }
        }
    }

    if args.scenario.runs_parity() {
        let message_only = message_from_response(
            client
                .send_message(&request_with_payload(MESSAGE_ONLY_REQUEST_TEXT, false))
                .await
                .map_err(|error| format!("message-only request failed: {error}"))?,
            "message-only",
        )?;
        assert_text(first_text(&message_only)?, &expected_message_only_text, "message-only")?;

        let failed_task = task_from_response(
            client
                .send_message(&request_with_payload(TASK_FAILURE_REQUEST_TEXT, false))
                .await
                .map_err(|error| format!("task-failure request failed: {error}"))?,
            "task-failure",
        )?;
        assert_state(&failed_task.status.state, TaskState::Failed, "task-failure")?;
        assert_text(task_text(&failed_task)?, &expected_failed_text, "task-failure")?;

        let input_required_task = task_from_response(
            client
                .send_message(&request_with_payload(MULTI_TURN_START_REQUEST_TEXT, false))
                .await
                .map_err(|error| format!("multi-turn start failed: {error}"))?,
            "multi-turn start",
        )?;
        assert_state(&input_required_task.status.state, TaskState::InputRequired, "multi-turn start")?;
        assert_text(task_text(&input_required_task)?, &expected_input_required_text, "multi-turn start")?;
        assert_task_history(&input_required_task, MULTI_TURN_START_REQUEST_TEXT, "multi-turn start")?;

        let multi_turn_completed = task_from_response(
            client
                .send_message(&request_with_payload_ids(
                    MULTI_TURN_CONTINUE_REQUEST_TEXT,
                    false,
                    Some(input_required_task.id.clone()),
                    Some(input_required_task.context_id.clone()),
                ))
                .await
                .map_err(|error| format!("multi-turn continuation failed: {error}"))?,
            "multi-turn continuation",
        )?;
        assert_state(&multi_turn_completed.status.state, TaskState::Completed, "multi-turn continuation")?;
        assert_text(
            task_text(&multi_turn_completed)?,
            &expected_multi_turn_complete_text,
            "multi-turn continuation",
        )?;
        assert_task_history_entries(
            &multi_turn_completed,
            &[MULTI_TURN_START_REQUEST_TEXT, MULTI_TURN_CONTINUE_REQUEST_TEXT],
            "multi-turn continuation",
        )?;

        let mut scenario_stream = client
            .send_streaming_message(&request_with_payload(STREAMING_REQUEST_TEXT, false))
            .await
            .map_err(|error| format!("streaming scenario request failed: {error}"))?;
        let mut streaming_chunks = Vec::new();
        let mut saw_append = false;
        let mut saw_stream_start = false;
        let mut saw_stream_complete = false;
        while let Some(event) = scenario_stream.next().await {
            let event = event.map_err(|error| format!("streaming scenario event failed: {error}"))?;
            match event {
                StreamResponse::Task(task) => {
                    saw_stream_start = true;
                    assert_state(&task.status.state, TaskState::Working, "streaming scenario task")?;
                    assert_text(task_text(&task)?, &expected_streaming_start_text, "streaming scenario task")?;
                }
                StreamResponse::ArtifactUpdate(update) => {
                    streaming_chunks.push(first_artifact_text(&update.artifact)?);
                    if update.append == Some(true) {
                        saw_append = true;
                    }
                }
                StreamResponse::StatusUpdate(update) => {
                    assert_state(&update.status.state, TaskState::Completed, "streaming scenario status")?;
                    assert_text(
                        first_text(
                            update
                                .status
                                .message
                                .as_ref()
                                .ok_or_else(|| "streaming scenario completion was missing a message".to_string())?,
                        )?,
                        &expected_streaming_complete_text,
                        "streaming scenario status",
                    )?;
                    saw_stream_complete = true;
                }
                StreamResponse::Message(_) => {
                    return Err("streaming scenario yielded an unexpected message event".to_string());
                }
                _ => {}
            }
        }
        if !saw_stream_start || !saw_stream_complete {
            return Err("streaming scenario did not emit the expected task/status events".to_string());
        }
        if streaming_chunks != vec!["streaming chunk 1".to_string(), "streaming chunk 2".to_string()] {
            return Err(format!("streaming scenario artifact chunks mismatch: got {streaming_chunks:?}"));
        }
        if !saw_append {
            return Err("streaming scenario did not emit an append artifact update".to_string());
        }

        let long_running_task = task_from_response(
            client
                .send_message(&request_with_payload(LONG_RUNNING_REQUEST_TEXT, true))
                .await
                .map_err(|error| format!("long-running request failed: {error}"))?,
            "long-running",
        )?;
        let long_running_completed = match long_running_task.status.state {
            TaskState::Working => {
                assert_text(
                    task_text(&long_running_task)?,
                    &expected_long_running_start_text,
                    "long-running",
                )?;
                wait_for_task_state(&client, &long_running_task.id, TaskState::Completed, "long-running").await?
            }
            TaskState::Completed => long_running_task,
            ref other => {
                return Err(format!(
                    "unexpected long-running task state: got {other:?}, want Working or Completed"
                ));
            }
        };
        assert_text(
            task_text(&long_running_completed)?,
            &expected_long_running_complete_text,
            "long-running completion",
        )?;

        let data_types_task = task_from_response(
            client
                .send_message(&request_with_payload(DATA_TYPES_REQUEST_TEXT, false))
                .await
                .map_err(|error| format!("data-types request failed: {error}"))?,
            "data-types",
        )?;
        assert_state(&data_types_task.status.state, TaskState::Completed, "data-types")?;
        assert_text(task_text(&data_types_task)?, &expected_data_types_text, "data-types")?;
        assert_data_types_task(&data_types_task, "data-types")?;

        let extended_card = client
            .get_extended_agent_card(&GetExtendedAgentCardRequest::default())
            .await
            .map_err(|error| format!("get_extended_agent_card failed: {error}"))?;
        assert_extended_card_metadata(&extended_card, "extended-card")?;
    }

    Ok(())
}

#[tokio::main]
async fn main() {
    let args = match parse_args() {
        Ok(args) => args,
        Err(error) => {
            eprintln!("{error}");
            process::exit(2);
        }
    };

    if let Err(error) = run(args).await {
        eprintln!("{error}");
        process::exit(1);
    }
}
