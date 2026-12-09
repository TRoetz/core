# Message Broker Standards

An enterprise message broker (e.g. Azure Service Bus, Amazon SQS/SNS, Google Pub/Sub, RabbitMQ, Apache ActiveMQ) is the backbone for reliable, asynchronous, loosely coupled integration between applications, data platforms and AI workloads. Use it whenever direct coupling would add unnecessary risk, complexity or scaling limits. It complements the API gateway, serverless compute and event routing.

## 1. Principles

- **Loose coupling first** — senders know nothing about consumers' implementation, databases, hosting or even who the future consumers are.
- **Reliable delivery** — messages represent business transactions.
- **Contract driven** — every message follows an approved, versioned contract.
- **Observable** — every message is traceable from creation to completion.
- **Secure by default** — inherits enterprise identity, network and encryption controls.

## 2. Queues vs topics

| | Queue (point-to-point) | Topic + subscriptions (publish/subscribe) |
|---|---|---|
| Delivery | Each message processed by one consumer | Each message delivered to every subscription |
| Typical use | Commands, ERP updates, financial processing, batch and long-running jobs, AI job processing | Business events such as *CustomerCreated*, *PropertyUpdated*, *SupplierApproved* fanned out to CRM, analytics, search |
| Rule | Owner, support team and contract per queue | Publishers must not know who subscribes; subscribers stay independent |

## 3. Naming

Names identify domain, purpose and environment. Example convention (adapt prefixes to your platform):

```text
Queue:        q-<service>-<purpose>-<env>     e.g. q-payments-processing-prd
Topic:        t-<domain>-<event>-<env>        e.g. t-customer-created-prd
Subscription: sub-<consumer>-<env>            e.g. sub-analytics-prd
```

## 4. Message contracts

Producers and consumers agree the contract before implementation. Each contract defines purpose, business meaning, source system, version, schema and validation rules. JSON (with JSON Schema) is preferred; Avro for high-volume scenarios; XML only where a vendor requires it. Contracts are version-controlled, reviewed, documented and discoverable (see *Event Registry and Schema Governance*).

## 5. Standard metadata

Every message carries:

```json
{
  "messageId": "...",
  "correlationId": "...",
  "sourceSystem": "...",
  "eventType": "...",
  "schemaVersion": "...",
  "timestamp": "...",
  "classification": "..."
}
```

The correlation ID stays unchanged from API → broker → function → database → report.

## 6. Reliability

- **Dead-lettering** — every production queue and subscription has a DLQ. Messages are dead-lettered on validation failure, contract violation or exhausted retries. Each DLQ has an owner, monitoring, and an investigation, resolution and replay procedure. Failed messages never disappear silently.
- **Retries** — exponential backoff (e.g. 5s, 20s, 60s), configurable and bounded. Infinite retries are prohibited.
- **Duplicates** — enable broker duplicate detection for business-critical queues where available, and make consumers idempotent regardless (no duplicate customers or invoices).
- **Ordering** — enforce only when needed (workflows, financial ledgers, regulated processes) using sessions/partition keys/FIFO; it limits scale, so justify it. Logging, analytics and monitoring events rarely need it.

## 7. Security

- Authenticate with workload identities; avoid shared access keys and connection strings.
- Authorise with role-based access and least privilege (send-only vs listen-only).
- Encrypt in transit; minimise, classify and protect sensitive content in messages.
- Business-critical namespaces use private endpoints, private DNS and restricted network access.

## 8. Monitoring

Track queue depth, topic backlog, processing latency, DLQ counts, error rates and throughput. Alert on queue growth, dead-letter arrivals, delivery failures and processing delays. Feed metrics into central monitoring and the SIEM.

## 9. Retention

Each queue and topic documents its retention period, replay needs and audit needs, balancing legal/regulatory obligations, business requirements and cost.

## 10. Ownership and lineage

Each messaging component has a business owner, technical owner, support team and data owner. Each flow identifies producer, consumer(s), support and escalation contacts, plus source, destination and transformations so lineage can be traced:

```text
Producer -> Queue/Topic -> Consumer -> Data product -> Report -> AI consumer
```

## 11. AI messaging

AI workloads use the broker for knowledge ingestion, document processing, workflow execution and agent-to-agent communication. Their messages keep classification, ownership, lineage and auditability. AI services must not consume uncontrolled queues, unknown contracts or unclassified information.

## Review questions

- Why is asynchronous messaging the right choice here, and is each flow correctly modelled as a queue (command) or topic (event)?
- Is there a versioned, published contract for every message, and who approves changes to it?
- Do all messages carry the standard metadata, including correlation ID, schema version and classification?
- What is the retry policy, when are messages dead-lettered, and who monitors and replays the DLQ?
- Are consumers idempotent, and is duplicate detection enabled where the broker supports it?
- Does any flow require strict ordering, and if so how is it achieved and what throughput limit does that impose?
- How do producers and consumers authenticate, and are permissions separated into send vs receive with least privilege?
- Does any message carry personal or sensitive data that could be replaced by a reference?
- What retention and replay requirements apply, and are they documented?
- Which alerts exist for backlog growth, processing delay and dead-letter arrivals, and who receives them?
