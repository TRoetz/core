# Windshift Crew

Windshift Crew is a team of AI agents that plans and delivers software work
through [Windshift](../README.md). Windshift's backlog is the source of truth,
and Crew is an MCP client of it. Crew ships separately from Windshift as its own
binary, Docker image and `crew/v*` release tags, but lives in this repository so
it can reuse Windshift's Go packages and Svelte UI components.

The team has fifteen roles: Product Owner, Architect, Solution Architect, Software
Architect, Lead Designer, Lead UI Designer, Designer, Lead Developer, Developer, Tester,
DevOps, Support and three Database Engineers (Snowflake, Power BI, and Integration with
SSIS/dbt). Humans negotiate new work with the PO, Architect and Lead Designer in the Crew
Console. Approved work becomes Windshift items, which the delivery roles then pick up.
Each role works as its own Windshift bot user (`crew-<role>`) with its own token and an
allow-listed set of MCP tools.

The three design roles form a recursive chain: the **Solution Architect** breaks a project
into Epics and writes the high-level design, the **Software Architect** turns each Epic
into UML, C4, class-breakdown and database-architecture pages, and the **Lead UI
Designer** designs the interface for each Epic that has one. Each design is a Windshift
page linked from the Epic, and Epics and Tasks follow a user-story + Gherkin convention
(see the `crew-epic-design` skill).

> Status: Phase 0 (foundations) is done: the CLI, role profiles, MCP client,
> `doctor`, console, contract tests and the import boundary. The Negotiate panel
> and the Workspaces view from Phase 2 are also done. The orchestrator and the
> delivery executors come in Phases 1 and 3 to 5.

## Quick start

```sh
# 1. Windshift with MCP enabled
MCP_ENABLED=true ./windshift

# 2. Crew
cd frontend && npm run build:crew && cd ..   # optional: console UI
make crew                                    # -> ./crew-bin
cp crew/crew.example.yaml crew.yaml
export CREW_WINDSHIFT_TOKEN=...              # PAT, plus CREW_TOKEN_<ROLE> per role
./crew-bin roles                             # show the team
./crew-bin doctor                            # connectivity + per-role tool access
./crew-bin serve                             # console on http://127.0.0.1:8090
```

To run Windshift and Crew together in Docker, see `deploy/crew/docker-compose.yml`.

## Commands

| Command | Purpose |
|---|---|
| `crew version` | Build version (set via ldflags) |
| `crew roles [--json]` | Enabled roles after `crew.yaml` overrides |
| `crew doctor [--json]` | Checks the config, `GET /api/version`, the MCP connection, AWP (when enabled) and whether each role token can see the role's tools |
| `crew serve [--listen] [--rooms-file]` | Crew Console (embedded SPA), `/api/{health,version,roles,ai}`, `/api/negotiate/*`, `/api/projects` and `/api/awp/*` |
| `crew agent <role> [--workspace KEY] [--dir PATH] [--thinking]` | Runs a crew member's agent session (harness adaptor, e.g. omp over RPC) in this terminal: type prompts, `/steer`, `/follow`, `/abort`, `/quit`; questions and approvals are asked inline |
| `crew ai [--json] [--test] [--role]` | Resolved AI connection, provider and model per role; `--test` probes each connection |
| `crew awp status / projects / sync / push / pull / orchestrate` | AgenticWorkPlatform integration: project sync, work item relay and orchestration (see below) |
| `crew pack list [--dir]` | Pages in the knowledge pack |
| `crew pack apply [-w KEY] [--parent-id] [--update] [--dry-run] [--json] [--dir]` | Writes the knowledge pack into a Windshift workspace as pages (idempotent; existing pages are kept unless `--update`) |

Global flag: `-c/--config` (default `crew.yaml`). If the file is missing, Crew
falls back to the local defaults (`http://localhost:8080`).

## AI configuration

Crew reuses Windshift's provider layer (`internal/llm`, same provider catalog).
`crew.yaml` `ai.connections` lists named connections. A connection either
mirrors a Windshift AI connection (`windshift_connection`), or names its own
`provider_type`, `model`, `base_url` and `api_key_env`. Each role selects one
with `roles.<role>.ai.connection`, so the Architect, the Developers and Support
can each use a different provider and model. Check the result with `crew ai`.

If no connections are configured, every role uses Windshift's own AI assistant
(`POST /rest/api/v1/ai/chat`) with its role token. Windshift adds its assistant
prompt and tool definitions (about 32k tokens), so the server's model needs a
context window well above 32k. Otherwise requests fail with "exceeds the
available context size"; configure a direct connection instead.

## Negotiate and Workspaces (Console)

`crew serve` opens the Console at `http://127.0.0.1:8090`.

- **Negotiate**: start by picking a Windshift workspace. Crew projects are listed
  first and marked ★. You can also create a workspace (name, key, description)
  with **New workspace**. A new workspace gets the crew assigned straight away;
  for an existing one, use **Assign crew**. Below the picker, the workspace's
  portfolio backlog is shown as a tree: its top hierarchy levels, such as
  Initiatives › Epics. From the tree you can:
  - **Discuss** any item, which opens it as a room.
  - Use **+** to create a child, for example a new Epic under an Initiative.
  - Use **New initiative** to start a new top-level item.

  A room is a Windshift item. Human messages are posted as item comments. The
  Product Owner, the Architect and the Lead Designer then reply in turn as
  `[crew:discussion]` comments; `@architect`-style mentions address one role.
  **Approve** asks the PO to break the item down one hierarchy level: an
  Initiative becomes Epics, and an Epic becomes Stories or Tasks. The PO creates
  them as child items and posts a `[crew:decision]` comment. The room index is
  kept in `.crew/rooms.json` next to `crew.yaml` (`--rooms-file`).
  Console-assigned workspaces are kept in `projects.json` in the same folder.
  The discussion itself stays in Windshift.
- **Workspaces**: one card per crew project. That covers projects in `crew.yaml`
  plus workspaces assigned in the Console; with neither, every shared workspace
  gets a card. Each card shows the crew roster: whether each bot user is a
  member of the workspace and its assigned items. It also shows the negotiation
  rooms and Windshift's own agent runs, with links to the workspace's *Agents*
  and *New agent* pages in Windshift. A Console-assigned workspace can be
  unassigned there; its Windshift data is kept.

API: `GET /api/negotiate/{negotiators,workspaces,rooms}`, `POST
/api/negotiate/rooms[/attach]` (create takes optional `item_type_id` and
`parent_id`), `GET /api/negotiate/rooms/{key}`, `POST
/api/negotiate/rooms/{key}/{messages,approve}`, `GET /api/projects[/{workspace}]`,
`GET|POST /api/projects/workspaces` (choices and create), `GET
/api/projects/{workspace}/backlog`, `POST /api/projects/{workspace}/{assign,unassign}`.
Creating a workspace needs a token that is allowed to create workspaces in Windshift.
Every POST must send `Content-Type: application/json`, which blocks cross-site form posts.

## Skills, harness adaptors and agent terminals

Each crew member can work in its own **terminal**: an agent session run by a
swappable **harness adaptor**. **OMP** is the first adaptor; Crew starts
`omp --mode rpc-ui` (or `rpc`) and speaks its JSON-lines RPC protocol.

- **Skills.** Members get `SKILL.md` playbooks in the omp format. Built-in
  skills live in `crew/roles/skills`; `skills.dirs` adds team skills. Choose
  them per member with `roles.<role>.skills` or in the Console. Only the
  member's skills are loaded (`--skills`).
- **Configuration.** The member's harness settings are layered, lowest first:
  the built-in default, `harness` in `crew.yaml`, `roles.<role>.harness`, and
  then Console edits (Team → **Configure**, stored in `.crew/members.json`).
  The settings are adaptor, mode, model, thinking, approval mode, per-tool
  approvals, bash rules, restricted folders, built-in tools, cost and time
  caps, session persistence and the unattended policy. The executable
  (`harness.command`) can only be set in `crew.yaml`.
- **Governance.** `governance` in `crew.yaml` caps every layer: allowed
  adaptors and approval modes (`yolo` only when listed), a cost ceiling,
  always-denied tools and extra work roots. Members with read-only repository
  access never get the edit and write tools.
- **Windshift access.** The member's allowed Windshift MCP tools are
  registered with the agent as host tools (`windshift_<tool>`). Crew runs them
  with the member's own token, so the agent process never sees a Windshift
  token, and Crew removes `CREW_*` variables from the agent's environment.
  With `harness.mcp: isolate` (the default), the agent also does not load
  the MCP servers from the user's omp config or the project's MCP files: Crew
  writes `<work dir>/.omp/mcp.json` with each of them disabled for the
  session's lifetime. A project's own `.omp/mcp.json` is never overwritten;
  the session refuses to start instead. `mcp: inherit` needs
  `governance.allow_mcp_inherit`. MCP servers that come from installed omp
  extensions or plugins aren't covered by this.
- **Terminals.** In the Console, the **Terminals** tab starts a session for a
  member, in a workspace's project `path`, a governance work root or the
  member's own folder (`.crew/agents/<role>`). Output streams into xterm.js.
  Approvals and questions (select, confirm, input and forms) are answered
  inline, and the composer sends a prompt, steer, follow-up or abort. With
  `unattended: deny`, questions are refused while nobody watches. `crew agent
  <role>` runs the same session in an OS terminal.

API: `GET /api/skills`, `GET /api/harness`, `PUT|DELETE
/api/roles/{role}/harness` (`{harness, skills}`), `GET|POST /api/terminals`,
`GET|DELETE /api/terminals/{id}`, `GET /api/terminals/{id}/events` (SSE with
replay), `POST /api/terminals/{id}/{input,answer}`.

To add an adaptor, implement `harness.Adapter` (`crew/internal/harness`) and
register it in `newAgentHarness` (`crew/cmd/crew/serve.go`).

## AgenticWorkPlatform integration

Crew can integrate with an AgenticWorkPlatform (AWP) instance: a governed
agent platform with projects, work items, orchestration runs and approvals,
exposing its catalog over MCP at `/mcp`. Enable it with the `awp:` section in
`crew.yaml` (see `crew.example.yaml`).

- **Project sync.** `crew awp sync` mirrors the crew's projects (plus
  Console-assigned workspaces) into AWP projects, matched by name; the
  mapping is stored in `.crew/awp.json`.
- **Push.** `crew awp push --workspace <id> [keys…]` creates a governed AWP
  work item per Windshift item, correlated via `sourceSystemId`
  (`windshift:<workspace>/<key>`). Already-pushed items are never pushed twice.
- **Pull.** `crew awp pull --workspace <id> [--comment]` reads the AWP work
  item and orchestration run state. AWP has no push channel, so this is the
  relay: with `--comment`, changed states are posted as `[crew:awp]` comments
  on the Windshift items.
- **Orchestrate.** `crew awp orchestrate --workspace <id> <key>` runs the
  pushed item's plan through AWP's orchestrator synchronously (blocks until
  the run finishes or waits at an approval gate).

The Console exposes the same under `GET /api/awp/status`,
`GET /api/awp/projects` and `POST /api/awp/{sync,push,pull,orchestrate}`.
`crew doctor` checks AWP connectivity when the integration is enabled.

Identity is carried in the `X-Actor-Id`/`X-Tenant-Id` headers, which AWP only
accepts where its `Auth:DevHeaders` option is on (local development);
production AWP uses Entra JWT, which this connector does not implement.

## Discussion and design record

Agents discuss in Windshift item comments, never only in Crew. They use
`[crew:discussion] role=… topic=…` comments, the Product Owner records
`[crew:decision]` comments, and they hand off work with `[crew:handoff]`
comments. Designs, ADRs and diagrams are Windshift pages linked to the item.
Role validation enforces this: every role must be able to comment, and every
design role must be able to create and link pages. See
`roles/prompts/team_protocol.md`.

## Knowledge pack (templates and standards)

`crew pack apply` writes an **Engineering Handbook** page tree into the
workspace. It holds three templates (Architecture Decision Record, Technical
Solution Design, Integration and API Design) and four sets of standards
(Architecture, Integration, Data and Information, Platform). Each standard ends
with *Review questions*. The Architect fills in copies of the templates for
features, and asks the relevant review questions on the feature as
`[crew:discussion]` comments.

The built-in pack (`crew/pack/default`) is a vendor- and organisation-neutral
**example**. To use your own, set `knowledge.dir` (or pass `--dir`) to a folder
of markdown files:

- every folder needs an `_index.md`
- each page's title is its first `# ` heading
- pages are ordered by file name

Re-running `apply` is safe: it matches existing pages by title under the same
parent.

## Layout

```
crew/
  cmd/crew/            CLI entry point
  roles/               embedded role profiles (YAML) + prompts + team protocol
  pack/                knowledge pack loader + embedded example pack (pack/default)
  internal/config/     crew.yaml loader, role overrides, AI connections
  internal/ai/         per-role AI resolution on Windshift's internal/llm
  internal/knowledge/  writes a knowledge pack to Windshift pages over MCP
  internal/mcpclient/  go-sdk MCP client (the only runtime path to Windshift data)
  internal/awp/        AgenticWorkPlatform connector: project sync + work item relay
  internal/doctor/     environment checks
  internal/console/    HTTP server for the console SPA + Crew API
  internal/skills/     SKILL.md catalog (built-in + team dirs)
  internal/harness/    adaptor interface, member config resolver, Windshift host-tool bridge
  internal/harness/omp OMP RPC adaptor
  internal/terminals/  running agent sessions, replay, unattended policy
  release.sh           versioned Linux/Windows/macOS packages (same method as ../release.sh)
  contracts/           compile-time contract tests against Windshift's MCP tool registry
  web/                 embeds web/dist (built from frontend/src/crew)
frontend/src/crew/     Crew SPA (reuses frontend/src/lib components and design tokens)
frontend/vite.crew.config.js
```

## Runtime boundary

Crew may import Windshift's library packages, such as `internal/llm`,
`repoprep`, `redact` and `models`. It must not import Windshift's server
internals: `repository`, `services`, `handlers`, `router`, `routes`, `restapi`,
`mcp`, `aitools`, `itemevents`, `standardagent` and `middleware`. At runtime it
reaches Windshift data only through MCP or REST. `depguard` in `.golangci.yml`
enforces two rules:

- `crew-runtime-boundary`: Crew code (tests excluded) must not import the
  packages above.
- `windshift-no-crew`: Windshift code must not import `windshift/crew/...`.

The only exception is the test-only `crew/contracts` package. It reads
`aitools.Default` to check that every tool a role relies on still exists and is
non-destructive. If a Windshift change breaks Crew, CI fails in the same PR.

## Build and release

| Target | Output |
|---|---|
| `make crew-frontend` | `crew/web/dist` (gitignored; **never** `frontend/dist`, which the Windshift binary embeds) |
| `make crew` | `crew-bin` (current platform) |
| `make crew-build-linux` / `crew-build-windows` / `crew-build-windows-arm64` | `crew-bin_unix` / `crew-bin.exe` / `crew-bin-windows-arm64.exe` |
| `make crew-test` / `make crew-lint` | Go + vitest / golangci-lint for `crew/...` |
| `make crew-image` | `windshift-crew:local` from `crew/Dockerfile` |
| `make crew-release` | `crew/release.sh build`: Linux (amd64/arm64), Windows (amd64/arm64) and macOS packages plus `SHA256SUMS.txt` in `dist/releases/` |

`crew/release.sh` mirrors Windshift's `release.sh`: same commands (`build`,
`release`) and flags (`-v`, `--skip-frontend`, `--skip-security-checks`), with
versions taken from `crew/v*` tags. The version is injected into
`windshift/internal/version`.

## Dogfooding

Point a Crew project at this repository and a stable Windshift instance (see
`crew.example.yaml`). Windshift can then be maintained by the Crew team, with
humans approving features, merges and releases.

## Licence

AGPL-3.0, the same as Windshift (see `../LICENSE`).
