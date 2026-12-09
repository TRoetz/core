# Event Routing Standards

An event router (e.g. Azure Event Grid, Amazon EventBridge, Google Eventarc, Knative Eventing, or NATS) distributes lightweight event notifications in near real time to many subscribers. It is part of the event backbone alongside the event registry, schema registry, message broker, API gateway and serverless compute.

## 1. When to use routing vs a broker

| Use event routing for | Use the message broker for |
|---|---|
| Broadcasting that something happened to many consumers | Guaranteed delivery of business transactions |
| Lightweight notifications and platform events (`BLOB.CREATED`, `PIPELINE.COMPLETED`) | Commands and reliable work processing |
| Publishers unaware of consumers | Long-running workflows, ordering, sessions |
| Cloud-native reactive triggers | Financial or other must-not-lose transactions |

Approved use cases: business events (`CUSTOMER.CREATED`, `CONSENT.APPROVED`), platform events (`FILE.UPLOADED`, `SECRET.UPDATED`), data platform events (`DATAPRODUCT.PUBLISHED`) and AI events (`KNOWLEDGE.INDEXED`, `AGENT.ACTION.COMPLETED`).

## 2. Principles

- **Event first** — an event states a fact; it does not tell consumers what to do.
- **Publisher independence** — publishers do not know who, how many or where consumers are.
- **Subscriber independence** — subscribers deploy independently and cannot affect publishers.
- **Events are governed assets** — catalogued, versioned and owned.
- **Observable** — publication and delivery are traceable.

## 3. Naming and identity

Use `<DOMAIN>.<NOUN>.<VERB>` or `<NOUN>.<VERB>` business facts, e.g. `FINANCE.INVOICE.APPROVED`, `AI.KNOWLEDGE.INDEXED`. Avoid `RunSync`, `ProcessCustomer`, `UpdateTable`, `ExecuteJob`.

Every routed event references an Event Registry entry and carries `eventId`, `schemaId`, `schemaVersion`, `producerId` and `producerVersion`.

## 4. Envelope and schemas

Use the canonical envelope from *Event Registry and Schema Governance* (CloudEvents-aligned). Mandatory: `messageId`, `correlationId`, `eventId`, `schemaId`, `schemaVersion`, `producerId`, `occurredUtc`, `payload`. Schemas follow `Major.Minor` versioning: optional additions are minor; breaking changes need a new major version, consumer review and approval.

## 5. Ownership

- **Publishers** have business, technical, support and data owners and are registered; each event identifies publisher, producer ID, version and environment.
- **Subscribers** are discoverable: name, owner, purpose and environment (e.g. *analytics platform — data product ingestion — data team*). This enables impact analysis and change management.

## 6. Delivery failures

Endpoints go down, functions fail, networks and auth break. Failed deliveries must generate telemetry and alerts and be recoverable:

- Configure retry policy and event time-to-live deliberately.
- Route undeliverable events to a dead-letter destination (storage container, broker DLQ or processing queue).
- Every dead-letter destination has an owner, monitoring and a recovery process.

## 7. Security

- Authenticate publishers and deliveries with workload identity / OAuth rather than shared keys; validate webhook endpoints.
- Grant subscribers least privilege and explicit access.
- Use private endpoints and restricted network access for business-critical topics.
- Encrypt in transit and at rest.

## 8. Sensitive information — notify, then fetch

Event routing is for notification, not for broadcasting sensitive data. Events carry references, identifiers and metadata:

```json
{ "eventId": "CUSTOMER.CREATED", "customerId": "12345" }
```

not names, addresses, dates of birth, financial or authentication data. Consumers that need detail retrieve it through an authorised API:

```text
Event router -> Notification -> Secure API -> Authorised data retrieval
```

Broadcasting personal, financial, authentication or restricted data requires explicit approval.

## 9. Monitoring and correlation

Monitor published, delivered and failed events, retries, dead-letters and delivery latency; alert on delivery failures, dead-letter growth, endpoint failures and subscription health. Every event carries the same correlation ID through API → router → function → data platform → report.

## 10. AI and lineage

AI agents act as publishers and subscribers; their events identify event ID, schema, agent identity, classification and lineage, and they are registered in the Event Registry. Event flows (publisher → event → subscriber → data product → report → AI agent) appear in the data governance catalogue.

## Review questions

- Is event routing the right fit, or does any flow need guaranteed delivery, ordering or long-running processing that a broker should handle?
- Does every routed event map to a registered event ID and schema version?
- Are all subscribers known, owned and documented with their purpose?
- What retry policy and time-to-live are configured, and where do undeliverable events land?
- Who monitors the dead-letter destination, and what is the recovery procedure?
- Do event payloads contain personal or sensitive data that should be replaced with identifiers plus a secure API lookup?
- How are publishers authenticated and webhook/subscriber endpoints validated?
- Are subscribers idempotent and tolerant of duplicate or out-of-order delivery?
- Which delivery and latency alerts exist, and is the correlation ID preserved end to end?
- If AI agents publish or subscribe, are they registered and their events attributable?
