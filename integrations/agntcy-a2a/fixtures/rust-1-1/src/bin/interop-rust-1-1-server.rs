// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

// The A2A 1.1 twin of ../../rust/src/bin/interop-rust-server.rs: the same agent, built on the
// dev-1.1 crates. It serves 1.0 and 1.1 by default and 1.1 alone with `--versions 1.1`.

use std::collections::HashMap;
use std::env;
use std::sync::Arc;
use std::time::Duration;

use a2a::*;
use a2a_grpc::GrpcHandler;
use a2a_pb::proto::a2a_service_server::A2aServiceServer;
use a2a_server::{
    AgentExecutor, DefaultRequestHandler, ExecutorContext, InMemoryPushConfigStore,
    InMemoryTaskStore, StaticAgentCard,
};
use axum::Router;
use futures::StreamExt;
use futures::stream::{self, BoxStream};
use tokio::net::TcpListener;
use tokio::time::sleep;
use tonic::transport::Server;

const PENDING_REQUEST_TEXT: &str = "pending";
const MESSAGE_ONLY_REQUEST_TEXT: &str = "message-only";
const TASK_FAILURE_REQUEST_TEXT: &str = "task-failure";
const MULTI_TURN_START_REQUEST_TEXT: &str = "multi-turn start";
const MULTI_TURN_CONTINUE_REQUEST_TEXT: &str = "multi-turn continue";
const STREAMING_REQUEST_TEXT: &str = "streaming";
const LONG_RUNNING_REQUEST_TEXT: &str = "long-running";
const DATA_TYPES_REQUEST_TEXT: &str = "data-types";
const EXTENDED_CARD_SCHEME_ID: &str = "bearer_token";

#[derive(Clone, Copy)]
enum TransportProtocol {
    JsonRpc,
    Rest,
    Grpc,
}

impl TransportProtocol {
    fn from_str(value: &str) -> Self {
        match value {
            "jsonrpc" => Self::JsonRpc,
            "rest" => Self::Rest,
            "grpc" => Self::Grpc,
            other => panic!("unsupported protocol: {other}"),
        }
    }

    fn name(self) -> &'static str {
        match self {
            Self::JsonRpc => "jsonrpc",
            Self::Rest => "rest",
            Self::Grpc => "grpc",
        }
    }
}

struct InteropExecutor;

fn first_text(message: Option<&Message>) -> String {
    message
        .and_then(|message| message.parts.iter().find_map(Part::as_text))
        .unwrap_or_default()
        .to_string()
}

fn build_agent_card(
    card_port: u16,
    protocol: TransportProtocol,
    grpc_port: Option<u16>,
    versions: &[A2AVersion],
    extended: bool,
) -> AgentCard {
    let base_url = format!("http://127.0.0.1:{card_port}");
    let (name, interface_url, binding) = match protocol {
        TransportProtocol::JsonRpc => (
            "CSIT Rust 1.1 JSON-RPC Agent",
            format!("{base_url}/rpc"),
            TRANSPORT_PROTOCOL_JSONRPC,
        ),
        TransportProtocol::Rest => (
            "CSIT Rust 1.1 REST Agent",
            base_url.clone(),
            TRANSPORT_PROTOCOL_HTTP_JSON,
        ),
        TransportProtocol::Grpc => (
            "CSIT Rust 1.1 gRPC Agent",
            format!(
                "http://127.0.0.1:{}",
                grpc_port.expect("gRPC transport requires a dedicated port")
            ),
            TRANSPORT_PROTOCOL_GRPC,
        ),
    };
    let description = if extended {
        "Rust 1.1 interoperability fixture for CSIT (extended)"
    } else {
        "Rust 1.1 interoperability fixture for CSIT"
    };

    // One interface per served version at the same URL, newest first.
    let interfaces = versions
        .iter()
        .rev()
        .map(|version| {
            AgentInterface::new(interface_url.clone(), binding)
                .with_protocol_version(version.as_str())
        })
        .collect();

    let mut card = AgentCard::new(name, description, VERSION)
        .with_supported_interfaces(interfaces)
        .with_capabilities(
            AgentCapabilities::default()
                .with_streaming(true)
                .with_push_notifications(true)
                .with_extended_agent_card(true),
        );
    card.default_input_modes = vec!["text/plain".to_string()];
    card.default_output_modes = vec!["text/plain".to_string()];
    card.skills = scenario_skills();
    card.security_schemes = Some(HashMap::from([(
        EXTENDED_CARD_SCHEME_ID.to_string(),
        SecurityScheme::HttpAuth(
            HttpAuthSecurityScheme::new("Bearer")
                .with_description("Bearer token authentication")
                .with_bearer_format("JWT"),
        ),
    )]));
    card
}

fn scenario_skills() -> Vec<AgentSkill> {
    vec![
        build_skill("message-only", "Returns a message response without creating a task."),
        build_skill("task-lifecycle", "Creates, lists, fetches, and cancels tasks."),
        build_skill("task-failure", "Returns a failed task response."),
        build_skill("task-cancel", "Creates a cancelable working task."),
        build_skill("multi-turn", "Requests more input before completing the task."),
        build_skill("streaming", "Streams task and artifact updates."),
        build_skill("long-running", "Returns early and completes asynchronously."),
        build_skill("data-types", "Produces text, structured data, and URL parts."),
    ]
}

fn build_skill(id: &str, description: &str) -> AgentSkill {
    AgentSkill::new(
        id,
        id,
        description,
        vec!["csit".to_string(), "scenario-parity".to_string()],
    )
}

fn build_task_message(task_id: &str, context_id: &str, text: impl Into<String>) -> Message {
    Message::new(Role::Agent, vec![Part::text(text)])
        .with_task_id(task_id)
        .with_context_id(context_id)
}

fn build_task(ctx: &ExecutorContext, state: TaskState, text: impl Into<String>) -> Task {
    // The history is the client's messages, as in the 1.0 fixtures. A 1.1 handler also keeps the
    // agent's earlier status messages in the stored history, which the Task replaces here.
    let mut history: Vec<Message> = ctx
        .stored_task
        .as_ref()
        .and_then(|task| task.history.clone())
        .unwrap_or_default()
        .into_iter()
        .filter(|message| message.role == Role::User)
        .collect();
    if let Some(message) = ctx.message.clone() {
        let should_append = history
            .last()
            .map(|entry| entry.message_id != message.message_id)
            .unwrap_or(true);
        if should_append {
            history.push(message);
        }
    }

    let status = TaskStatus::new(state).with_message(build_task_message(
        &ctx.task_id,
        &ctx.context_id,
        text,
    ));
    let task = Task::new(ctx.task_id.clone(), ctx.context_id.clone(), status);
    if history.is_empty() {
        task
    } else {
        task.with_history(history)
    }
}

fn build_status_update(
    ctx: &ExecutorContext,
    state: TaskState,
    text: impl Into<String>,
) -> TaskStatusUpdateEvent {
    let status = TaskStatus::new(state).with_message(build_task_message(
        &ctx.task_id,
        &ctx.context_id,
        text,
    ));
    TaskStatusUpdateEvent::new(ctx.task_id.clone(), ctx.context_id.clone(), status)
}

fn build_artifact_update(
    ctx: &ExecutorContext,
    artifact_id: &str,
    parts: Vec<Part>,
    append: bool,
    last_chunk: bool,
) -> TaskArtifactUpdateEvent {
    TaskArtifactUpdateEvent::new(
        ctx.task_id.clone(),
        ctx.context_id.clone(),
        Artifact::new(artifact_id, parts).with_name(artifact_id),
    )
    .with_append(append)
    .with_last_chunk(last_chunk)
}

fn build_data_types_artifact(task_id: &str) -> Artifact {
    Artifact::new(
        format!("{task_id}-artifact"),
        vec![
            Part::text("structured summary"),
            Part::data(serde_json::json!({
                "kind": "report",
                "items": 2,
            })),
            Part::url("https://example.invalid/diagram.svg")
                .with_media_type("image/svg+xml")
                .with_filename("diagram.svg"),
        ],
    )
    .with_name("data-types-artifact")
    .with_description("Mixed content artifact for scenario parity")
}

fn message_text(ctx: &ExecutorContext) -> String {
    first_text(ctx.message.as_ref())
}

impl AgentExecutor for InteropExecutor {
    fn execute(&self, ctx: ExecutorContext) -> BoxStream<'static, Result<StreamResponse, A2AError>> {
        let request_text = message_text(&ctx);

        match request_text.as_str() {
            MESSAGE_ONLY_REQUEST_TEXT => {
                let response = StreamResponse::Message(Message::new(
                    Role::Agent,
                    vec![Part::text("rust server message-only response")],
                ));
                Box::pin(stream::once(async move { Ok(response) }))
            }
            TASK_FAILURE_REQUEST_TEXT => {
                let response = StreamResponse::Task(build_task(
                    &ctx,
                    TaskState::Failed,
                    "rust server failed task",
                ));
                Box::pin(stream::once(async move { Ok(response) }))
            }
            MULTI_TURN_START_REQUEST_TEXT => {
                let response = StreamResponse::Task(build_task(
                    &ctx,
                    TaskState::InputRequired,
                    "rust server needs more input",
                ));
                Box::pin(stream::once(async move { Ok(response) }))
            }
            MULTI_TURN_CONTINUE_REQUEST_TEXT => {
                let response = StreamResponse::Task(build_task(
                    &ctx,
                    TaskState::Completed,
                    "rust server multi-turn completed",
                ));
                Box::pin(stream::once(async move { Ok(response) }))
            }
            STREAMING_REQUEST_TEXT => {
                let working = StreamResponse::Task(build_task(
                    &ctx,
                    TaskState::Working,
                    "rust server streaming started",
                ));
                let artifact_id = format!("{}-stream", ctx.task_id);
                let first_artifact = StreamResponse::ArtifactUpdate(build_artifact_update(
                    &ctx,
                    &artifact_id,
                    vec![Part::text("streaming chunk 1")],
                    false,
                    false,
                ));
                let second_artifact = StreamResponse::ArtifactUpdate(build_artifact_update(
                    &ctx,
                    &artifact_id,
                    vec![Part::text("streaming chunk 2")],
                    true,
                    true,
                ));
                let completed = StreamResponse::StatusUpdate(build_status_update(
                    &ctx,
                    TaskState::Completed,
                    "rust server streaming complete",
                ));
                Box::pin(stream::iter(vec![
                    Ok(working),
                    Ok(first_artifact),
                    Ok(second_artifact),
                    Ok(completed),
                ]))
            }
            LONG_RUNNING_REQUEST_TEXT => {
                let started = StreamResponse::Task(build_task(
                    &ctx,
                    TaskState::Working,
                    "rust server long-running started",
                ));
                let progress = StreamResponse::StatusUpdate(build_status_update(
                    &ctx,
                    TaskState::Working,
                    "rust server long-running progress",
                ));
                let completed = StreamResponse::StatusUpdate(build_status_update(
                    &ctx,
                    TaskState::Completed,
                    "rust server long-running complete",
                ));
                Box::pin(
                    stream::once(async move { Ok(started) })
                        .chain(stream::once(async move {
                            sleep(Duration::from_millis(150)).await;
                            Ok(progress)
                        }))
                        .chain(stream::once(async move {
                            sleep(Duration::from_millis(150)).await;
                            Ok(completed)
                        })),
                )
            }
            DATA_TYPES_REQUEST_TEXT => {
                let task = build_task(&ctx, TaskState::Completed, "rust server data-types ready")
                    .with_artifacts(vec![build_data_types_artifact(&ctx.task_id)]);
                let response = StreamResponse::Task(task);
                Box::pin(stream::once(async move { Ok(response) }))
            }
            _ => {
                let response_text = format!("rust server received: {request_text}");
                let state = if request_text == PENDING_REQUEST_TEXT {
                    TaskState::Working
                } else {
                    TaskState::Completed
                };
                let response = StreamResponse::Task(build_task(&ctx, state, response_text));
                Box::pin(stream::once(async move { Ok(response) }))
            }
        }
    }

    fn cancel(&self, ctx: ExecutorContext) -> BoxStream<'static, Result<StreamResponse, A2AError>> {
        let response = StreamResponse::StatusUpdate(build_status_update(
            &ctx,
            TaskState::Canceled,
            "rust server canceled task",
        ));
        Box::pin(stream::once(async move { Ok(response) }))
    }
}

struct Args {
    port: u16,
    protocol: TransportProtocol,
    grpc_port: Option<u16>,
    versions: Vec<A2AVersion>,
}

fn parse_versions(value: &str) -> Vec<A2AVersion> {
    let versions: Vec<A2AVersion> = value
        .split(',')
        .map(|version| {
            A2AVersion::parse(version)
                .unwrap_or_else(|| panic!("--versions: unknown A2A version {version:?}"))
        })
        .collect();
    assert!(!versions.is_empty(), "--versions needs at least one version");
    versions
}

fn parse_args() -> Args {
    let mut args = env::args().skip(1);
    let mut port = 19092;
    let mut protocol = TransportProtocol::JsonRpc;
    let mut grpc_port = None;
    let mut versions = vec![A2AVersion::V1_0, A2AVersion::V1_1];

    while let Some(arg) = args.next() {
        match arg.as_str() {
            "--port" => {
                let value = args.next().expect("--port requires a numeric argument");
                port = value.parse::<u16>().expect("--port value must fit in u16");
            }
            "--grpc-port" => {
                let value = args
                    .next()
                    .expect("--grpc-port requires a numeric argument");
                grpc_port = Some(
                    value
                        .parse::<u16>()
                        .expect("--grpc-port value must fit in u16"),
                );
            }
            "--protocol" => {
                let value = args
                    .next()
                    .expect("--protocol requires either 'jsonrpc', 'rest', or 'grpc'");
                protocol = TransportProtocol::from_str(&value);
            }
            "--versions" => {
                let value = args
                    .next()
                    .expect("--versions requires a comma-separated list such as '1.0,1.1'");
                versions = parse_versions(&value);
            }
            other => panic!("unknown argument: {other}"),
        }
    }

    Args {
        port,
        protocol,
        grpc_port,
        versions,
    }
}

#[tokio::main]
async fn main() {
    let Args {
        port,
        protocol,
        grpc_port,
        versions,
    } = parse_args();
    let public_card = build_agent_card(port, protocol, grpc_port, &versions, false);
    let extended_card = build_agent_card(port, protocol, grpc_port, &versions, true);
    let handler = Arc::new(
        DefaultRequestHandler::new(InteropExecutor, InMemoryTaskStore::new())
            .with_protocol_versions(versions.clone())
            .with_push_config_store(InMemoryPushConfigStore::new())
            .with_extended_agent_card(extended_card),
    );
    let card_producer = Arc::new(StaticAgentCard::new(public_card));

    let app = match protocol {
        TransportProtocol::JsonRpc => Router::new()
            .nest("/rpc", a2a_server::jsonrpc::jsonrpc_router(handler))
            .merge(a2a_server::agent_card::agent_card_router(card_producer)),
        TransportProtocol::Rest => Router::new()
            .merge(a2a_server::rest::rest_router(handler))
            .merge(a2a_server::agent_card::agent_card_router(card_producer)),
        TransportProtocol::Grpc => {
            let grpc_port = grpc_port.expect("gRPC transport requires --grpc-port");
            let card_listener = TcpListener::bind(("127.0.0.1", port))
                .await
                .expect("agent card listener should bind");
            let card_app =
                Router::new().merge(a2a_server::agent_card::agent_card_router(card_producer));
            let grpc_addr = format!("127.0.0.1:{grpc_port}")
                .parse()
                .expect("gRPC address should parse");
            let grpc_service = A2aServiceServer::new(GrpcHandler::new(handler));

            println!(
                "rust 1.1 grpc fixture listening on http://127.0.0.1:{grpc_port} with card http://127.0.0.1:{port}"
            );

            let card_server = tokio::spawn(async move {
                axum::serve(card_listener, card_app)
                    .await
                    .expect("agent card server should run");
            });

            Server::builder()
                .add_service(grpc_service)
                .serve(grpc_addr)
                .await
                .expect("gRPC server should run");

            let _ = card_server.await;

            return;
        }
    };

    let listener = TcpListener::bind(("127.0.0.1", port))
        .await
        .expect("listener should bind");

    println!(
        "rust 1.1 {} fixture listening on http://127.0.0.1:{port}",
        protocol.name()
    );
    axum::serve(listener, app).await.expect("server should run");
}
