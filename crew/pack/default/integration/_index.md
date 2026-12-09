# Integration Standards

Example integration architecture standards for the Architect agent to apply when reviewing solution designs and delivery plans. They are vendor-neutral and organisation-agnostic: adapt the conventions, thresholds and example technologies to your own platform and approved technology catalogue.

Each page describes a capability standard and ends with review questions the Architect should ask of a solution and its delivery.

## Pages

1. [Integration Principles](01-integration-principles.md) — API first, contract first, event-driven where appropriate, loose coupling, idempotency, secure and observable by default, governed AI actions.
2. [Serverless Functions Standards](02-serverless-functions.md) — runtime, hosting, structure, configuration, retries, testing and deployment of functions.
3. [Message Broker Standards](03-message-broker.md) — queues vs topics, contracts, metadata, dead-lettering, retries, duplicates, ordering and security.
4. [Event Registry and Schema Governance](04-event-registry-and-schema-governance.md) — event identity, registry metadata, schemas, compatibility, envelope, lineage and replay.
5. [Event Routing Standards](05-event-routing.md) — lightweight event distribution, delivery failure handling and notify-then-fetch for sensitive data.
6. [API Management Standards](06-api-management.md) — gateway topology, products, security and traffic policies, lifecycle, APIOps and agent access.
7. [Secrets and Workload Identity Standards](07-secrets-and-workload-identity.md) — identity instead of secrets, secrets stores, rotation, certificates, audit and AI prompt hygiene.
8. [REST API Standards](08-rest-api.md) — URIs, methods, status codes, paging, idempotency, errors, versioning, OpenAPI and authentication.
9. [Integration Pattern Catalogue](09-integration-pattern-catalog.md) — approved integration patterns, a selection matrix, advanced patterns and AI patterns.
