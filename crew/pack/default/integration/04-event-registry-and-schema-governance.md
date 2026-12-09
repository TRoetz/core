# Event Registry and Schema Governance

In event-driven architectures the event itself is a business asset. Events such as `CUSTOMER.CREATED`, `INVOICE.PAID` or `AGENT.ACTION.REQUESTED` represent business activity, state changes, data movement and AI or automation actions. They should be governed like APIs, data products and reports.

An **Event Registry** is the authoritative catalogue of approved events; a **Schema Registry** holds their technical contracts. Tooling examples: Confluent/Apicurio Schema Registry, AWS Glue Schema Registry, Azure Schema Registry, EventCatalog, or a Git repository of AsyncAPI/JSON Schema files with CI validation as a starting point.

## 1. Principles

- **Events are enterprise assets** — applications publish them, business domains own them.
- **Contracts before code** — business definition, technical contract, ownership and versioning exist before implementation.
- **Event identity never changes** — business meaning is stable; schemas evolve.
- **Schemas are governed** — changes are visible, reviewed and compatibility checked.
- **No special path for AI** — AI-generated events follow exactly the same rules.

## 2. Event identity and naming

Every event has a permanent identifier expressing business meaning, using `<DOMAIN/NOUN>.<PAST-TENSE VERB>`:

```text
CUSTOMER.CREATED   PROPERTY.UPDATED   ASSET.INSPECTED   INVOICE.APPROVED   PAYMENT.RECEIVED
```

Event types: **state** (something changed), **lifecycle** (something started/ended, e.g. `CONSENT.APPROVED`), **action** (something occurred) and **AI** (`AGENT.ACTION.REQUESTED`). Avoid implementation names such as `UpdateCustomer`, `RunProcess`, `SyncErpData`. Organise the catalogue by domain (customer, property, asset, finance, AI…).

## 3. Registry metadata

```yaml
eventId: CUSTOMER.CREATED
eventName: Customer Created
description: A new customer record has been established
businessDomain: Customer
businessOwner: Customer Services
technicalOwner: Integration Platform Team
classification: Internal
status: Active
producers: [crm-system]
consumers: [billing, analytics-platform, enterprise-search]
schemaId: SCH-0001
currentVersion: "3.0"
retention: { operational: 7d, analytical: 2y }
```

Producers and consumers are also registered (id, name, application, capability, owner, environment, version, purpose). **Only registered producers may publish enterprise events**, and consumer visibility enables impact analysis.

## 4. Lifecycle and certification

| Lifecycle state | Meaning |
|---|---|
| Draft | Under development |
| Proposed | Ready for review |
| Approved | Approved for use |
| Active | In production |
| Deprecated | Retirement date and consumer migration plan defined |
| Retired | No longer supported |

Certification levels signal trust: **Draft**, **Team approved** (single business area), **Enterprise certified** (cross-domain; requires ownership, schema governance, monitoring, classification and documentation).

## 5. Schemas

The event defines meaning; the schema defines structure. One event may have several schema versions (`CustomerCreated` 1.0, 1.1, 2.0). Each schema has an ID, `Major.Minor` version, owner, steward and domain.

| Schema type | Use |
|---|---|
| JSON Schema | Preferred for messages, events and API payloads |
| OpenAPI | REST APIs |
| AsyncAPI | Event and messaging contracts |
| Avro / Protobuf | Streaming and high-volume events |
| XML Schema | Only where a vendor requires it |

### Compatibility rules

- **Minor (backward compatible)** — new optional fields, new metadata.
- **Major (breaking)** — removed or renamed fields (e.g. `customerId` → `customerNumber`), changed meaning or types. Requires a new major version, consumer review and approval.

### Validation

Validate at publish time, at consume time and in CI/CD (compatibility checks against the registry) to prevent contract drift, invalid messages and consumer failures.

## 6. Canonical event envelope

All events use one envelope that separates platform metadata from payload. Align it with the CNCF **CloudEvents** specification where possible.

```json
{
  "messageId": "",
  "correlationId": "",
  "eventId": "CUSTOMER.CREATED",
  "schemaId": "SCH-0001",
  "schemaVersion": "3.0",
  "producerId": "crm-system",
  "producerVersion": "",
  "classification": "Internal",
  "occurredUtc": "",
  "payload": {}
}
```

## 7. Ownership and classification

| Role | Responsible for |
|---|---|
| Business owner | Meaning and business rules |
| Technical owner | Publication and consumption |
| Data owner | Quality and classification |
| Steward | Metadata and documentation |

Events inherit the organisation's information classification (e.g. Public, Internal, Sensitive, Confidential, Restricted), recorded in the registry, the message metadata and the data catalogue.

## 8. Observability, replay and retention

- Record per event: event ID, schema ID/version, producer ID/version, consumer ID, correlation ID, message ID and timestamp. Track publish success/failure, latency, consumer failures and dead-letters.
- Replay (analytics rebuild, consumer recovery, AI re-indexing) is controlled, authorised and audited; sensitive events may be non-replayable.
- Document operational, analytical and audit retention periods in the registry.

## 9. Lineage and discoverability

Events, schemas, producers and consumers are catalogued in the data governance catalogue (e.g. Microsoft Purview, Collibra, DataHub, OpenMetadata) so you can answer: who produced it, which schema, who consumed it, and which data products, reports and AI agents depend on it.

```text
Capability -> Application -> Event -> Broker -> Consumer -> Data product -> Report -> AI agent
```

Expose the registry itself via an API (get event, current schema, consumers, owner, lineage) for self-service, CI/CD checks and AI architecture assistants.

## 10. AI and agents

AI events (`PROMPT.SUBMITTED`, `RESPONSE.GENERATED`, `AGENT.ACTION.REQUESTED/COMPLETED`, `KNOWLEDGE.RETRIEVED`) must be registered with owners and classification. Agents publish and consume only approved events using governed schemas, under identifiable identities with audit trails. Unregistered AI events and ad-hoc JSON payloads to unknown consumers are prohibited.

## Review questions

- Is every event this solution publishes or consumes registered, with a stable business-named ID, owners and classification?
- Are event names past-tense business facts rather than implementation commands?
- Where are the schemas stored, and which compatibility mode is enforced in CI/CD?
- Does any planned change remove, rename or retype a field, and if so is there a new major version and consumer migration plan?
- Are events validated at publish time, at consume time and in the build pipeline?
- Do all events use the canonical envelope (CloudEvents-aligned) with correlation ID, schema version and producer ID?
- Is the producer registered and authorised to publish this event, and are all consumers known for impact analysis?
- What lifecycle state and certification level is each event at, and is it fit for cross-domain consumption?
- What are the replay and retention rules, and who can authorise a replay?
- Can lineage be traced from this event through to downstream data products, reports and AI consumers?
- If AI agents emit events, are those events registered and attributable to a specific agent identity?
