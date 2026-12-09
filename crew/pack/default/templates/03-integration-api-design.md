# Integration and API Design

**Integration:** [Integration name]
**Date:** [YYYY-MM-DD]
**Author(s):** [Names/roles]
**Related design / ADRs:** [Links]
**Status:** [Draft | In Review | Approved]

## 1. Overview
[Which systems are integrated, and the business outcome this supports.]

## 2. Parties
| System | Role (Source / Target / Both) | Owner / Team | Contact |
|--------|-------------------------------|--------------|---------|
|        |                               |              |         |

**System of record:** [ ]
**Data owner:** [ ]

## 3. Integration Pattern
[e.g. Request/response API, publish/subscribe events, command messaging, file batch, change data capture, webhook. Note why this pattern was chosen.]

## 4. Interface Details
- **Protocol:** [e.g. REST, GraphQL, gRPC, AMQP]
- **Endpoint(s) / topic(s):** [ ]
- **Authentication:** [e.g. workload/managed identity, OAuth 2.0 client credentials, mTLS]
- **Authorisation:** [Scopes, roles or policies; least privilege]
- **Data format and schema:** [e.g. JSON with OpenAPI/AsyncAPI, Avro]

## 5. Data Contract
| Field | Type | Required | Description | Personal / Sensitive? |
|-------|------|----------|-------------|-----------------------|
|       |      |          |             |                       |

## 6. Sequence / Flow
[Link or embed a sequence diagram of the request/response or event flow.]

## 7. Reliability
- **Retry strategy:** [Count, delay, backoff; no infinite retries]
- **Idempotency:** [Keys / message IDs; duplicate and replay behaviour]
- **Error handling:** [Error categories, codes returned to consumers]
- **Dead-letter handling:** [Queue, owner, monitoring, replay process]

## 8. Volume and Performance
- **Expected volume / frequency:** [ ]
- **Latency requirement:** [ ]
- **Rate limiting / throttling:** [ ]

## 9. Security and Privacy
[Encryption in transit and at rest, data masking, network access controls, audit logging, applicable privacy obligations.]

## 10. Observability
[Correlation ID propagation, key metrics, alert thresholds, dashboards.]

## 11. Versioning and Change
[Versioning scheme, how breaking changes are introduced, deprecation notice period.]

## 12. AI / Agent Consumers
[Any AI or agent consumers, their identity, permitted actions and human approval points. Write "None" if not applicable.]

## 13. Testing
[Unit, contract, integration and end-to-end testing approach.]

## 14. Rollback
[How to disable or roll back the integration safely.]

## 15. Approval
| Name | Role | Decision | Date |
|------|------|----------|------|
|      |      |          |      |

---
*Example template — adapt to your organisation.*
