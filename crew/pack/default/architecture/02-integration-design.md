# Integration Design

An integration design defines how information moves between systems, services, data products and AI consumers. It is the implementation-level architecture for one integration and ensures it is secure, reliable, observable, supportable and governed.

**Applies to:** APIs, events, messaging, file transfers, change data capture, data product publishing, process orchestration, vendor integrations and AI/agent integrations. Every production integration should have an integration design. Use the *Integration and API Design* template.

## Principles

- **Business purpose first** — every integration supports a stated business outcome.
- **Explicit ownership** — accountable owners for the data and the service.
- **Contract first** — the interface contract is agreed before implementation.
- **Secure by design** — identity, access and data protection are part of the design.
- **Observable by default** — every transaction can be traced and monitored.
- **AI ready** — interfaces can be safely consumed by AI and agent clients.

## Purpose, parties and ownership

- **Business purpose:** outcome, process and capability supported, expected value, criticality. "Sync table A to system B" is not a purpose; "keep property data current in the customer portal to enable self-service" is.
- **Source and destination:** each system, its owner, which is the system of record, and the classification of data moved.
- **Data ownership:** data owner, steward, classification, retention requirements and approval to share. No integration proceeds without a data owner.
- **Service ownership:** service owner, technical owner, business owner and support team, accountable for health, support, lifecycle and risk.

## Contract, pattern and schema

**Contract.** Each interface (REST API, event, message, file, data product) has a version-controlled contract stating identifier, version, owner, consumers, schema and change process.

**Pattern.** Choose and document an approved pattern; custom patterns need architecture approval.

| Pattern | Typical use |
|---------|-------------|
| Request/response | Synchronous queries and commands needing an immediate answer |
| Publish/subscribe, event notification | Decoupled notification of state changes to many consumers |
| Command messaging | Reliable asynchronous instruction to one handler |
| Batch / file transfer | Bulk or scheduled exchange, often with external parties |
| Change data capture, data synchronisation | Replicating changes from a system of record |
| Process orchestration | Multi-step, long-running business flows |
| API facade, anti-corruption layer | Shielding consumers from legacy or vendor models |
| Agent-to-API, human-in-the-loop AI | AI agents acting through governed APIs with approval points |

**Schema.** Define the payload with a standard format (e.g. OpenAPI, AsyncAPI, JSON Schema, Avro, XML Schema, a documented CSV spec), recording identifier, owner, version, classification and effective date. Schema changes are governed.

## Security

- **Authentication**, in order of preference: workload/managed identity → federated identity → certificate → secret. Avoid shared credentials. Use standards such as OAuth 2.0 / OpenID Connect via the identity provider.
- **Authorisation** via roles, claims, scopes or policies; least privilege, explicit access, auditable.
- **Privacy:** document classification, personal information, privacy obligations under applicable privacy and records legislation, encryption, audit logging and how sensitive data is protected end to end.

## Reliability

| Concern | Must document | Rule |
|---------|---------------|------|
| Retry | Count, delay, strategy (e.g. exponential backoff), failure threshold | No infinite retry loops |
| Idempotency | Mechanism (idempotency keys, sequence numbers, transaction IDs), duplicate and replay behaviour | Replay must be safe |
| Error handling | Business, technical and security error categories; recovery actions; correlation ID, meaningful codes | Never expose stack traces to consumers |
| Dead-lettering | Dead-letter queue, owner, monitoring, replay and escalation | No unmonitored dead-letter queues |
| Availability and recovery | Targets, RTO/RPO, recovery and replay process, failover | Test recovery periodically |

## Observability and support

- Propagate one **correlation ID** end to end (e.g. portal → API → message broker → back-end) and include it in logs, telemetry and events.
- Monitor throughput, errors, latency, retries, dead-letter activity, authentication failures and dependency health; critical integrations are monitored continuously.
- Name the support team, service owner, escalation path, vendor contacts and runbooks before production.

## AI and agent consumers

AI assistants, search, retrieval-augmented generation and agents are integration consumers and need explicit governance: agent identity and owner, approved actions and data sources, access scopes, human approval requirements and risk classification. Agents should reach systems through an API gateway and business APIs, not directly against databases, unless explicitly approved.

## Completeness checklist

- [ ] Source, destination, data owner and service owner identified
- [ ] Pattern selected; contract and schema documented
- [ ] Authentication, authorisation and privacy assessed
- [ ] Retry, idempotency, error and dead-letter handling documented
- [ ] Correlation, monitoring and support team defined
- [ ] AI/agent consumers and human approval points documented

## Review questions

1. What business process does this integration support, and what happens to the business if it stops for an hour or a day?
2. Which system is the system of record, and who is the data owner who approved this data being shared?
3. Why was this pattern chosen (e.g. events vs. synchronous API vs. batch), and what alternatives were rejected?
4. Where does the contract live, who approves changes, and how will consumers be told about breaking changes?
5. How does each side authenticate — can we use a workload identity instead of a shared secret?
6. Does the payload contain personal or sensitive information, and is every field actually needed?
7. What happens when the target is unavailable: how many retries, with what backoff, and what then?
8. If a message is delivered twice or replayed, what prevents a duplicate outcome?
9. Who monitors the dead-letter queue, and what is the replay procedure?
10. How can support trace a single transaction end to end using a correlation ID?
11. Will any AI agent call this interface, what actions can it take, and which require human approval?
12. How do we disable or roll back this integration safely if it misbehaves in production?
