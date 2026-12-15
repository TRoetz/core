# Agent Runtimes and Harness Adapters

How the agent systems in this ecosystem keep their execution layer pluggable,
and how work flows between them.

Three systems, two seams, one bridge:

- **AWP (AgenticWorkPlatform)** is a governed orchestration control plane. Its
  *brain* — whatever actually runs an agent's turn — sits behind a single
  interface: `IPlatformAgentRuntime`.
- **Windshift Crew** (`crew/`) is a team of agent roles working through
  Windshift. Its *hands* — the coding-agent harness a role works in — sit
  behind a second interface: `harness.Adapter`.
- Crew's AWP relay (`crew/internal/awp`) connects the two: it lets AWP's
  orchestrator act as one more execution backend for Windshift work.

Windshift remains the backlog and identity source of truth in both paths.

```mermaid
flowchart TB
  subgraph crew ["Windshift Crew (Go)"]
    profile["role profile<br/>executor: llm-loop / coding-cli<br/>harness.adapter + command/model/mcp"]
    reg["harness.Registry"]
    omp["omp Adapter<br/>terminal session, JSON-lines RPC<br/>normalized events"]
    llm["llm-loop<br/>Crew's own LLM loop + MCP tools"]
    relay["internal/awp relay<br/>project + work-item sync<br/>(awp.enabled, MCP /mcp)"]
  end
  subgraph awp ["AWP control plane (.NET)"]
    orch["WorkItemOrchestrator"]
    guard["GuardedAgentRuntime<br/>governed ToolGateway"]
    maf["MafAgentRuntime<br/>any OpenAI-compatible endpoint"]
    fake["FakeAgentRuntime<br/>Development / tests"]
  end
  ws[("Windshift<br/>backlog · identity · pages")]
  profile --> reg --> omp
  profile --> llm
  llm <--> ws
  relay -->|"push items · poll state<br/>sourceSystemId correlation"| orch
  orch --> guard
  guard --> maf
  guard --> fake
```

## AWP: one interface for the agent brain

`IPlatformAgentRuntime`
(`AgenticWorkPlatform/src/AgentRuntime/AgentPlatform.AgentRuntime.Abstractions/AgentRuntime.cs`)
is the only thing the orchestrator knows about. `WorkItemOrchestrator`
(`Orchestration/AgentPlatform.Orchestration.Durable/WorkItemOrchestrator.cs`)
calls `RunAsync` once per work package, validates the returned envelope, and
stores the agent's `structuredOutput` verbatim as the package's deliverable
artifact (`{packageId}.json`). Everything else — governance, claims, evidence,
deliverables — hangs off that contract, not off any particular LLM stack.

The registered implementations:

| Runtime | Role |
|---|---|
| `MafAgentRuntime` (`AgentPlatform.AgentRuntime.Maf`) | Microsoft Agent Framework on top of any OpenAI-compatible chat endpoint. Instructs the agent to answer with a strict JSON envelope (`summary`, `structuredOutput`, `claims`, `evidence`) and parses/validates it in-process, so malformed output surfaces as a schema violation instead of reaching orchestration. Per-profile instructions come from the host's `AgentInstructions` configuration, keyed by profile name. |
| `FakeAgentRuntime` | Returns a successful `"done"` result for any profile. Used by Development and the integration test harness; never a production path. |
| `GuardedAgentRuntime` | A decorator, not a brain: enforces the governed `ToolGateway` over whichever inner runtime it wraps. |

DI selection lives in `Program.cs`: the fake runtime is registered only when
the host runs in `Development` **and** `Orchestration:EnableFakeRuntime` is
true; otherwise the MAF runtime is registered when `Ai:Endpoint` is configured.
With neither, no runtime is registered and orchestration endpoints answer
`503 OrchestrationUnavailable` — the control plane still serves projects,
work items and governance, it just cannot execute.

**Adding another brain** (Semantic Kernel, AutoGen, a local model behind an
OpenAI-compatible shim, …) means implementing one interface and registering
it. The envelope contract and the instruction configuration are runtime-
agnostic: any runtime that honours the envelope gets the same governance,
deliverables and document pipeline.

### Design agents ride the same seam

The three design profiles — `solution-architect`, `software-architect`,
`lead-ui-designer` — carry their instructions in `AgentInstructions`
(`appsettings.json`) and require `structuredOutput` to be an object with
`summary` plus a `documents` array (`path`, `title`, `content` each, Gherkin
convention for Epics/Tasks). `DesignDocs/DesignDocMaterializer.cs` then writes
those documents to the project's `docs` folder (standalone mode) or upserts
them as Windshift pages (integration mode, via `DesignDocs:WindshiftWorkspaceId`).
Because instructions are configuration, not code, any runtime can serve the
design chain unchanged.

## Crew: swappable harness adapters

`crew/internal/harness` is the second seam. From its package doc:

> Package harness defines swappable coding-agent harness adaptors. A crew
> member works in a terminal through a Session that an Adapter starts; the
> adaptor translates its harness's protocol (e.g. omp's JSON-lines RPC) into
> the normalized Events, Requests and Answers defined here.

The seam is the `Adapter` interface — `Name`, `Description`, `Check(h
roles.Harness)` (can this harness run with this configuration?), and
`Start(ctx, spec) → Session` — held in a name-keyed `Registry`. Every adapter's
session emits the same normalized events (`status`, `text`, `thinking`,
`tool_start`/`tool_end`, `request`/answers, `notice`, `result`, `exit`), so
the console, negotiation flows, approvals and repo governance are harness-
agnostic.

Today the registry holds exactly one adapter: `harness.NewRegistry(omp.New())`
(`cmd/crew/serve.go`), driving the OMP coding agent in a terminal over
JSON-lines RPC (`crew/internal/harness/omp`).

Per-role selection lives in the role profiles (`crew/roles`):

- `Profile.Executor` is `llm-loop` (Crew's own LLM loop with its MCP tools) or
  `coding-cli` (an external coding-agent harness). It is validated in
  `Profile.Validate`, and `repo_access: write` requires `coding-cli` — a role
  that may write to a repo must work through a real harness session.
- `Profile.Harness` (`crew/roles/harness.go`) configures the session:
  `adapter` (registry name), `command`, `mode`, `model`, `thinking`, `mcp`,
  tool approvals, bash rules, restricted folders, tool list, cost and time
  budgets, `unattended`, session persistence.
- A member's effective harness = profile defaults, merged with `crew.yaml`
  overrides, then passed through `Govern(...)`
  (`crew/internal/harness/members.go`) which applies the repo-access policy.
  Governance is applied after configuration merge, so it cannot be opted out
  of by config.

**Adding a harness** (Claude Code, Copilot CLI, Codex CLI, …) means one new
`Adapter` implementation plus one line in the registry. Nothing else changes:
events, console, skills, approvals and governance already speak the normalized
protocol.

## The bridge: Crew ↔ AWP (`crew/internal/awp`)

The relay is **not** a harness adapter — it is a sync service. AWP has no push
channel (no webhooks or events), so Crew polls:

- Gated by `awp.enabled` in `crew.yaml`; requires `awp.url` (absolute
  http(s)), `awp.actor_id` (or `awp.actor_env`) and the tenant. Unlike
  Windshift, AWP identifies the caller with `X-Actor-Id`/`X-Tenant-Id` headers
  rather than a bearer token; when AWP runs with its Windshift identity bridge
  enabled (`Identity:Mode: windshift`), the same API also accepts
  Windshift-issued bearer tokens resolved to Windshift principals.
- Crew talks to AWP's catalog over MCP at `/mcp`.
- Crew syncs its projects to AWP projects, pushes Windshift items as governed
  work items correlated via `sourceSystemId`, and pulls their run state back
  into Windshift comments. Relay state persists in `awp.json` next to the
  rooms file; `crew doctor` dials the configured endpoint to verify
  connectivity.

So a piece of work can execute either inside a Crew member's harness session
or inside AWP's orchestrator — with whichever AWP runtime is configured — and
both backlogs stay in sync.

## The trio, coherently

| System | Responsibility |
|---|---|
| **Windshift** | Backlog, identity (users, groups, API tokens, pages). Source of truth in both execution paths. |
| **Crew** | The agent team: roles negotiate with humans in the console, deliver through item comments, and work via `llm-loop` or a registered harness adapter. Design roles publish their designs as Windshift pages linked from Epics. |
| **AWP** | Governed orchestration: projects, work items, runs, approvals, artifacts, evidence — with a runtime-swappable brain and the design-agent document pipeline. |

## Extension recipes

1. **New AWP runtime** — implement `IPlatformAgentRuntime.RunAsync`, return
   the validated envelope, register it in `Program.cs` DI. Per-profile
   behaviour stays in `AgentInstructions` configuration.
2. **New Crew harness** — implement `harness.Adapter` (+ a `Session` that
   emits normalized events), register it in `cmd/crew/serve.go`, then reference
   it from a profile or override with `harness.adapter: <name>`.
3. **Route Crew work through AWP** — set `awp.enabled: true` with `awp.url`,
   `awp.actor_id` and tenant in `crew.yaml`; Windshift items then flow to AWP
   as governed work items automatically, with state relayed back to comments.

---

*References to AWP paths (`AgenticWorkPlatform/src/...`) are relative to the
[AgenticWorkPlatform](https://github.com/TRoetz/AgenticWorkPlatform)
repository; `crew/...` paths are in this repository.*