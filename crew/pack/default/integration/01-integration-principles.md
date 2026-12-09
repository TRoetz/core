# Integration Principles

Integration is a strategic capability, not just plumbing between systems. The goal is a secure, governed, reusable platform that supports business agility, service reuse, data sharing, event-driven architecture, AI and future modernisation.

Poor integration produces point-to-point sprawl, technical debt, security gaps, operational fragility, vendor lock-in, excessive coupling, inconsistent reporting and untrusted AI outcomes.

A typical target platform is built from a small set of capabilities:

| Capability | Purpose | Examples |
|---|---|---|
| API management / gateway | Single governed entry point for synchronous APIs | Azure API Management, AWS API Gateway, Apigee, Kong |
| Message broker | Reliable asynchronous messaging | Azure Service Bus, Amazon SQS/SNS, Google Pub/Sub, RabbitMQ |
| Event routing | Lightweight event fan-out | Azure Event Grid, Amazon EventBridge, Google Eventarc, Knative Eventing |
| Serverless / container compute | Integration and business logic | Azure Functions, AWS Lambda, Cloud Run, OpenFaaS |
| Workload identity and secrets | Credential-free authentication | Managed Identity, IAM roles, GCP service accounts, HashiCorp Vault |
| Observability | Logs, metrics, traces | OpenTelemetry, Azure Monitor, CloudWatch, Grafana stack |

Every integration should align with the principles below.

## 1. API first

Expose business and technical capabilities through managed APIs rather than database access or custom file exchanges. APIs give reuse (apps, portals, mobile, reporting, AI), discoverability, security, versioning and auditing, and the gateway becomes the control point.

```text
Consumer -> API gateway -> Business API -> System of record
```

Anti-pattern: an application reading or writing another system's database directly. Where a system offers supported APIs, prefer them.

## 2. Contract first

Design and agree the contract before building. A contract covers schema, behaviour, security, versioning and error handling (inputs, outputs, validation rules, error responses, security requirements). Use OpenAPI for REST, AsyncAPI for messaging, and JSON Schema (or Avro/XML Schema where needed) for payloads. Contracts are versioned, controlled artefacts.

## 3. Event-driven where appropriate

Not everything needs to be synchronous. Prefer events (e.g. *CustomerCreated*, *InvoiceApproved*) when immediacy is not required, there are multiple consumers, or high scale is needed. Benefits: scalability, loose coupling, resilience, replay and easy downstream consumption (including AI). Anti-pattern: synchronous APIs for every interaction.

## 4. Loose coupling

Systems should know as little as possible about each other. Consumers must not rely on another system's internal schemas, business logic or implementation details; they depend on a published business contract. This makes change, replacement and upgrades cheaper across applications, teams and vendors.

## 5. Idempotency

Repeating the same request must not cause unintended results. Retries, duplicate messages and network failures are normal. A *create customer* request carrying an idempotency key produces one record no matter how many times it is submitted. All business-critical integrations should be idempotent.

## 6. Secure by default

Security is never optional and exists from first deployment:

- Authentication and authorisation (OAuth 2.0 / OpenID Connect via the organisation's identity provider).
- Encryption in transit and at rest.
- Audit logging.
- Workload identities instead of stored credentials.

Prohibited: shared credentials, hard-coded secrets, unencrypted integrations.

## 7. Observable by default

If support cannot see it, they cannot support it. Every integration emits logs, metrics, traces and a correlation ID that flows end to end, feeding the central monitoring and security tooling. This underpins incident investigation, troubleshooting and performance management.

## 8. Versioned interfaces

Interfaces evolve; consumers need stability. Breaking changes require a new version (e.g. `/api/v2/customers`), a migration plan and consumer communication. Every version is documented, supported and has a retirement plan. Changing a contract without version control is prohibited.

## 9. Workload identity preferred

Cloud-hosted integrations authenticate with platform-managed workload identities (no secrets, no manual rotation, better auditability). See *Secrets and Workload Identity*. Anti-pattern: username/password or stored secrets in configuration.

## 10. No uncontrolled point-to-point integration

Point-to-point links create tight coupling, hidden dependencies, duplicated data, security gaps and painful upgrades. Use a gateway for synchronous calls and a broker for asynchronous ones:

```text
Consumer -> API gateway -> Service
Producer -> Message broker -> Consumer
```

Exceptions require architecture approval, a security review and an operational support agreement. Every integration must be registered, documented, owned and discoverable.

## 11. No AI agent action without an authorised interface and control

AI agents are integration consumers and producers and must not bypass integration governance. They act through approved APIs or integration services, never directly on production databases, unknown third-party APIs or shared service accounts.

Every AI action must be attributable to: agent identity, business owner, technical owner, data access scope, approval rules and an audit log. Agents operate with least privilege and respect information classification.

## Target state

Every integration is a governed asset rather than a project-specific connection: API-first, contract-driven, event-based where it helps, loosely coupled, secure and observable by default, with controlled AI automation and no uncontrolled point-to-point links.

## Review questions

- Which systems does this solution integrate with, and is each integration registered with an owner and documented contract?
- Are capabilities exposed through managed APIs, or is anything reading or writing another system's database or exchanging ad-hoc files?
- Have the API/event contracts (OpenAPI, AsyncAPI, JSON Schema) been agreed before implementation, including error responses?
- Which interactions genuinely need to be synchronous, and which could be events or queued messages?
- How are retries and duplicate requests handled — is every business-critical operation idempotent?
- How does each component authenticate, and are any shared credentials or stored secrets still in use?
- How is a single transaction traced end to end — is a correlation ID created at ingress and propagated everywhere?
- What is the versioning and deprecation plan when a contract needs a breaking change?
- Are there any point-to-point integrations, and if so, what justifies them and who has approved them?
- If AI agents act through this solution, what identity, permissions, approval rules and audit trail apply to their actions?
