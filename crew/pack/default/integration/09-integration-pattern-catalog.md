# Integration Pattern Catalogue

A catalogue of recognised integration patterns so solutions are consistent, secure, observable, supportable and reusable. Patterns reduce architecture risk and technical debt, improve interoperability and speed delivery. **Every integration should select a recognised pattern before implementation**; where none fits, seek architecture approval.

Technologies listed are examples only; choose from your organisation's approved technology catalogue.

## Selection principles

- **Choose the simplest pattern** that meets the requirement.
- **Prefer loose coupling.**
- **Secure by default** — align with identity, secrets and security standards.
- **Observable by default** — correlation IDs, monitoring, logging and audit trails.
- **AI is not an exception** — AI services use the same approved patterns.

## Selection matrix

| Requirement | Pattern |
|---|---|
| Immediate response | Request/response |
| Independent consumers of a fact | Publish/subscribe |
| Lightweight "something happened" | Event notification |
| Reliable work processing | Command messaging |
| Large scheduled workloads | Batch processing |
| File exchange | File transfer |
| Propagating database changes | Change data capture |
| Master/reference data replication | Data synchronisation |
| Multi-step workflow | Process orchestration |
| Multi-system transaction with rollback needs | Saga |
| Full history / state reconstruction | Event sourcing |
| Different read and write needs | CQRS |
| Shielding from legacy models | Anti-corruption layer |
| Simplifying consumption of many systems | API facade |
| Incremental legacy replacement | Strangler fig |
| Reusable governed data | Data product publishing |
| AI interacting with systems | Agent-to-API |
| AI grounded in enterprise content | Retrieval augmented generation |
| Controlling high-risk AI actions | Human approval before AI action |

## Core patterns

### Request/response

`Consumer -> API gateway -> Business service -> Response`. For lookups, validation and configuration retrieval where an immediate answer is needed. Not for long-running or high-volume asynchronous work. *Tech:* REST APIs behind an API gateway.

### Publish/subscribe

`Publisher -> Topic -> Subscribers A, B, C`. One-to-many distribution of business events (*CustomerCreated*, *AssetInspected*); publishers are unaware of subscribers. *Tech:* broker topics (e.g. Service Bus topics, SNS, Pub/Sub, Kafka) or an event router.

### Event notification

A lightweight signal that something happened (*FileUploaded*, *PipelineCompleted*); events notify, they do not carry large or sensitive payloads — consumers fetch detail via an API. *Tech:* event router (e.g. Event Grid, EventBridge, Eventarc).

### Command messaging

`System A -> Queue -> System B executes action`. A command expresses intent (*GenerateInvoice*, *CreateWorkOrder*, *IssueRefund*). Commands are idempotent, auditable and owned. *Tech:* broker queues.

### Batch processing

`Source -> Scheduled extract -> Processing -> Target` for periodic high-volume work (daily reporting, financial runs, historic migration). Not where near-real-time is required. *Tech:* serverless jobs, data pipelines (e.g. Data Factory, AWS Glue, Dataflow, Airflow).

### File transfer

`Source -> Secure storage -> Target` using CSV, JSON, XML or Parquet with ownership, validation and audit. *Tech:* object storage, managed SFTP, secure APIs. **Email attachments are not an integration mechanism.**

### Change data capture (CDC)

`Database -> CDC -> Integration platform -> Consumers`. Near-real-time propagation from systems of record to analytics, data products and synchronisation, without polling. *Tech:* database-native CDC, Debezium, vendor CDC services.

### Data synchronisation

`Master system -> Sync service -> Target systems` for customers, addresses, staff and reference data. Data ownership must be explicit. Anti-pattern: several systems updating the same record with no ownership rules.

### Process orchestration

An orchestrator holds process state and coordinates steps (onboarding, procurement, regulated processes). Processes are centrally visible and auditable. *Tech:* workflow engines (e.g. Camunda, Temporal, Durable Functions, AWS Step Functions).

### Anti-corruption layer (ACL)

`Modern system -> ACL -> Legacy system`. Translates legacy or vendor models into your business contracts so legacy terms, schemas and quirks do not leak into the target architecture. Eases later migration. *Tech:* APIs, functions, integration services.

### API facade

`Consumer -> Facade API -> Systems A, B, C`. Hides complexity behind one simplified contract (customer 360, property information, AI knowledge APIs).

## Advanced patterns

These add real complexity. Use them only with clear justification, team capability and operational ownership; a conventional CRUD model is often more appropriate.

### Event sourcing

Store state changes as an ordered sequence of immutable events and derive current state by replay (e.g. `APPLICATION.SUBMITTED → VALIDATED → INFO.REQUESTED → APPROVED`).

```text
Command -> Domain service -> Validate -> Append event -> Event store
                                           ├─> current state
                                           ├─> integration events
                                           └─> reporting projections
```

**Suits:** case lifecycles, approvals, regulated workflows, asset histories, AI action histories — where audit and historic reconstruction are business requirements.

**Event store must:** be immutable and tamper-protected; preserve ordering per aggregate; record event ID/type, schema ID/version, aggregate ID and sequential aggregate version (for optimistic concurrency), actor/workload identity, timestamp, correlation and causation IDs, and classification; support governed replay.

**Rules:**
- Snapshots are derived; the event history stays authoritative.
- Translate internal domain events into registered **integration events** before publishing; never leak internal domain events.
- Minimise sensitive data in immutable payloads (identifiers and references, no secrets, tokens or excess personal data); agree encryption, retention and disposal up front (consider crypto-shredding for erasure obligations).
- Replay requires an authorised operator, approved scope and range, idempotent targets, audit record, monitoring and post-replay reconciliation. No ad-hoc replay into production.
- Define availability, backup/recovery, retention, snapshot, projection rebuild, schema evolution and DR behaviour.
- AI free-form output should not automatically become an immutable business event — keep only the minimum governed evidence (recommendation generated, approval granted, action executed).

### CQRS

Separate the **command** model (changes state, enforces rules) from the **query** model (reads, no side effects).

```text
Consumer -> Command API -> Validation -> Write model -> Events/projection -> Read model <- Query API <- Consumer
```

**Suits:** different read/write scaling, complex write rules, multiple denormalised views, isolating operational writes from analytical reads, safe read-only AI access.

- Commands are business intentions (`SubmitApplication`, `ApproveInvoice`), each defining callers, input contract, validation, idempotency, outcome, failures, audit, correlation, approval needs and events produced.
- Queries define purpose, consumers, source, classification, filters/paging/sorting, freshness, contract and owners — and never change state.
- With asynchronous read models, make **eventual consistency** explicit: e.g. `POST` returns `202 Accepted`, consumers poll or are notified; specify propagation delay, completion detection, failure signalling, reconciliation and read-your-own-writes needs.
- AI agents normally get narrow query APIs; write access only through command APIs with dedicated identity, scopes, idempotency, validation, audit, rate limits and approval where required.

### Saga

Coordinates a process across services without a distributed transaction: a sequence of local transactions with **compensating actions** on failure.

- **Orchestrated** — a central orchestrator decides next step, retries, compensation and human escalation. Preferred for complex or regulated processes.
- **Choreographed** — services react to each other's events; fine for simple flows, hard to reason about as participants and failure paths grow.

Each step defines: ID, purpose, owning service, input/output contracts, timeout, retry policy, idempotency, success and failure events, compensation and a human intervention path.

Compensation is a *business* action, not necessarily a rollback (an issued invoice is compensated with a credit note, not deleted) and must be agreed with the business owner.

Saga state records saga and correlation IDs, current/completed/pending/failed steps, retries, compensation and approval state, initiator and timestamps. Handle transient failure, business rejection, timeout, duplicate and out-of-order responses, compensation failure and partial completion. **A saga must never remain silently incomplete** — dashboards show active, failed, stalled and aged sagas and the manual intervention queue.

Orchestration technology must support durable state, retries, compensation, timeouts, audit history, human tasks, versioned definitions and monitoring. AI may initiate or assist a saga, but material steps run through governed services, not the model.

### Strangler fig modernisation

Incrementally replace a legacy system by routing capabilities to modern services behind a facade while the legacy system keeps running: mostly legacy → mixed → mostly modern → legacy retired.

```text
Consumers -> API gateway / routing facade -> Modern service | Legacy system (via ACL)
```

- Decompose by **business capability** (lookup, submission, document retrieval, scheduling, notifications) and migrate each independently.
- Routing (by path, capability, cohort, feature flag, transaction type) is explicit, version-controlled, tested and observable.
- For every phase define current and future system of record, create/update authority, sync direction, conflict handling, reconciliation, cutover criteria and legacy write restrictions. **No parallel write authority** without an approved master-data and reconciliation design.
- Each capability has a current-state assessment, target design, migration wave, acceptance criteria, rollback plan, consumer transition plan, support owner and reconciliation evidence.
- Retire legacy only when consumers have moved, data is reconciled, required records are retained, support has accepted the replacement, monitoring works, licences/infrastructure can be removed, integrations are decommissioned and documentation is updated.
- AI agents use the facade so the backend can move without changing the agent's contract.

### Data product publishing

A data product is an owned, documented, quality-controlled, supported asset designed for consumption — not just a table or extract.

```text
Systems of record -> Ingestion -> Raw/Bronze -> Cleansed/Silver -> Curated/Gold data product
   -> semantic model | BI | governed API | secure data share | event stream | AI grounding index
```

- **Contract:** ID, name, description, domain, business/product/data/technical owners and steward, authoritative sources, schema, glossary definitions, quality measures, freshness commitment, classification, access method, retention, support, consumers, AI-use approval, version and lifecycle status.
- **Quality gates** before publication: completeness, accuracy, timeliness, uniqueness, validity, referential integrity, source reconciliation, schema, classification and sensitive-data checks.
- **Certification:** Draft → Domain approved → Enterprise certified → Deprecated → Retired.
- **Access** is purpose-based, owner-approved, classification-aligned, least privilege, time-limited where appropriate, audited and reviewed.
- **Lineage** from source through transformation to consumers, including reports, APIs, AI indexes, vector stores and agents.
- **Schema changes** are classified compatible / conditionally compatible / breaking; breaking changes need a new major version, impact analysis, migration guidance, communication and a retirement date.
- AI should consume enterprise-certified products; the contract states explicitly whether AI grounding, retrieval, evaluation, ML training, external model processing or agent decision support is approved. Approval for reporting does not imply approval for AI.

## AI patterns

### Agent-to-API

```text
AI agent -> API gateway -> Business API -> Business system
```

Every interaction carries agent identity, user context, correlation ID and an audit trail. Direct database or direct broker access by agents is prohibited unless explicitly approved.

### Retrieval augmented generation (RAG)

Grounds generative AI responses in content retrieved from approved sources, improving relevance and traceability under existing information governance. The model and the index are **never** systems of record; authority stays with the governed source.

```text
User -> Authenticated application -> AI gateway / orchestrator -> Authorised retrieval
     -> Search index / vector store (built from approved sources) -> Model -> Response with citations
```

- Index only approved, classified sources (preferably certified data products) and record lineage from source to index.
- Enforce the **user's** permissions at retrieval time (security trimming); never return content the user could not access directly.
- Keep indexes fresh: define refresh frequency and remove deleted or expired content.
- Return citations to source documents; log prompts, retrieved references and responses per the AI logging policy, without secrets.
- Route model calls through an AI gateway with identity, quotas, content safety and monitoring.
- Evaluate groundedness and accuracy before and after release.

### Human approval before AI-triggered action

AI may recommend; humans remain accountable.

```text
AI agent -> Recommendation -> Human approval -> Business API -> Execution
```

Required for financial approvals, regulatory decisions, material customer impact, data deletion, access changes and procurement. Capture approver, timestamp, recommended action, actual action and justification.

## Target state

Every integration aligns with a recognised pattern, every AI interaction uses governed interfaces, every automated action is attributable, and high-risk AI actions include human approval. The catalogue is the common reference for solution design, architecture review and vendor onboarding.

## Review questions

- Which catalogue pattern does each integration in this solution use, and is it the simplest one that meets the requirement?
- Where a non-catalogue pattern or a point-to-point link is proposed, what is the justification and who approved it?
- For synchronous calls, what happens when the provider is slow or unavailable — would a queued command or event be safer?
- For data synchronisation or strangler migrations, which system is authoritative for each entity in each phase, and how are conflicts reconciled?
- If event sourcing or CQRS is proposed, what concrete audit, reconstruction or scaling need justifies the extra complexity, and how is eventual consistency exposed to users?
- For multi-system processes, is there a saga with defined compensations, timeouts and a human intervention path, and how are stalled instances surfaced?
- Are files exchanged only through secure storage or SFTP with validation and audit — never email?
- For published data, is there a data product contract with quality gates, certification level, owners and explicit AI-use approval?
- How do AI agents reach business systems — through governed APIs with agent identity, user context and audit — and which actions require human approval?
- For RAG, are only approved sources indexed, are user permissions enforced at retrieval, and are citations returned?
- Which correlation, monitoring and audit mechanisms apply across every pattern used?
