# REST API Standards

REST APIs are the primary way to expose business capabilities, data services, integration services and AI-enabled services. Every API should give consumers the same predictable experience regardless of application, domain, team, vendor or platform. The standard applies to internal, external, vendor, data, AI and agent-action APIs, all published through the API gateway unless an exception is approved.

## 1. Principles

- **Resource-oriented** — APIs expose business entities as resources.
- **Nouns, not verbs** — `customers`, `properties`, `assets`; not `CreateCustomer` or `DeleteAsset`.
- **Stateless** — each request carries everything needed; no dependence on earlier requests.
- **Consistent** — behaviour is predictable across all services.
- **Machine-friendly** — understandable by developers, automation and AI agents.

## 2. URIs

```text
GET /api/v1/customers                      collection
GET /api/v1/customers/12345                single resource
GET /api/v1/customers/12345/contacts       child resources
GET /api/v1/properties/123/valuations      relationship
```

Lowercase, plural nouns, kebab-case for multi-word names (`service-requests`), business terminology rather than technical terms. Avoid `/api/GetCustomer` style paths.

## 3. Methods and status codes

| Method | Use |
|---|---|
| GET | Retrieve |
| POST | Create (or trigger a non-idempotent action) |
| PUT | Replace a whole resource |
| PATCH | Partial update |
| DELETE | Remove |

| Code | Meaning |
|---|---|
| 200 / 201 / 202 / 204 | OK / Created / Accepted for async processing / No content |
| 400 / 401 / 403 / 404 | Validation failure / Not authenticated / Forbidden / Not found |
| 409 / 429 | Business conflict / Rate limited |
| 500 / 503 | Unexpected error / Temporarily unavailable |

Follow standard HTTP semantics and use codes consistently across all APIs.

## 4. Querying

- **Filtering** — `GET /customers?status=active`, `GET /assets?assetType=road`; parameters in camelCase, validated and documented.
- **Sorting** — `?sort=name`, descending with a minus: `?sort=-createdDate`; document supported fields.
- **Pagination** — never return unbounded collections. Use `?page=2&pageSize=50` (or cursor-based paging for large/volatile data) with a documented maximum page size, and return metadata:

```json
{ "page": 2, "pageSize": 50, "totalItems": 1200, "totalPages": 24 }
```

## 5. Idempotency

Support an `Idempotency-Key` header on POST (and other non-idempotent) operations so retries, network failures and duplicate submissions do not create duplicate resources.

## 6. Errors

Use one error contract everywhere (or RFC 9457 *Problem Details*, mapping these fields):

```json
{
  "code": "CUSTOMER_NOT_FOUND",
  "message": "Customer not found.",
  "correlationId": "abc123",
  "details": [],
  "fieldErrors": []
}
```

`code`, `message` and `correlationId` are required. Never expose stack traces, internal paths, SQL errors or secrets.

## 7. Correlation

Accept a correlation ID header (e.g. `X-Correlation-Id`, or W3C `traceparent`); preserve it if supplied, generate it if missing, and propagate it unchanged through gateway, functions, broker and database. Return it in responses.

## 8. Versioning

- URI versioning: `/api/v1/...`, `/api/v2/...`.
- Major version = breaking change; requires a migration plan and consumer notification.
- Minor, backward-compatible changes (new optional fields, extra capabilities) do not change the URI version.
- Deprecated versions publish a retirement date and replacement guidance.

## 9. OpenAPI contract

Every API has an **OpenAPI 3.1** (or current approved) definition in source control, covering endpoints, parameters, responses, authentication, error contracts and examples. It is the authoritative contract and is linted and published to the API catalogue.

## 10. Authentication and authorisation

- OAuth 2.0 / OpenID Connect via the organisation's identity provider.
- Application authentication preference: workload identity → federated identity → certificate → secret.
- Vendors and partners use OAuth, B2B identity federation or federated workload identity.
- Anonymous production APIs are prohibited.

## 11. AI agent access

- Each agent has a unique identity, owner, classification and approved purpose, and authenticates with workload identity.
- Scopes are explicit and least privilege (`customer.read`, not `customer.*`).
- Every agent request captures agent identity, user context (on-behalf-of), correlation ID and timestamp.
- **Action APIs** used by agents (*create service request*, *initiate workflow*) go through the gateway and support audit logging, business approval rules, human escalation and traceability. Agents never access databases directly.

## 12. Governance metadata

Each API records name, version, owner, classification, support team and business domain; where relevant also `aiEnabled`, `agentAccessible`, approved models and risk classification.

## Review questions

- Are resources named as plural business nouns with consistent URIs, and are any verb-style endpoints present?
- Does each operation use the correct HTTP method and status codes, including 202 for asynchronous work and 409/429 where relevant?
- Are all collection endpoints paginated with a documented maximum page size, and are filter/sort fields documented?
- Which POST operations need idempotency keys, and how are duplicate keys detected and stored?
- Does every error use the standard error contract, and could any response leak stack traces or internal details?
- Is the OpenAPI definition complete, version-controlled, linted and published before consumers integrate?
- What is the versioning strategy, and how will breaking changes and deprecations be communicated?
- How are callers authenticated and what scopes do they need — is any endpoint anonymous?
- Is the correlation ID accepted, generated when missing, propagated downstream and returned to the caller?
- If AI agents call these APIs, what scopes, user context, approval rules and audit logging apply to their actions?
