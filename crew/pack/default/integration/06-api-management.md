# API Management Standards

An API management platform (e.g. Azure API Management, AWS API Gateway, Google Apigee, Kong, Tyk, WSO2) is the governed front door for synchronous APIs. It separates consumers from back-end implementations and applies security, traffic, observability and lifecycle controls consistently. All internal, partner, public and agent-facing APIs should be published through it unless an approved exception exists.

## 1. Principles

- **Single control point** — consumers call the gateway, never the back end directly.
- **Policy over code** — cross-cutting concerns (authentication, throttling, CORS, header handling, transformation) are gateway policies, not re-implemented per service.
- **Thin gateway** — no business logic or orchestration in gateway policies; keep it in services.
- **Productised APIs** — APIs are discoverable, documented, owned products with a lifecycle.
- **Everything as code** — gateway configuration, policies and API definitions are version-controlled and deployed by pipeline.

## 2. Topology

```text
Consumer -> (WAF / edge) -> API gateway -> Back-end service (private network)
```

- Separate gateway instances or workspaces per environment (dev, test, prod) at minimum.
- Back ends accept traffic only from the gateway (private networking, mutual TLS or gateway-validated tokens).
- Internet-facing APIs sit behind a web application firewall / DDoS protection.
- Consider separate internal and external gateways, or clearly segregated products, for different audiences.

## 3. API products and onboarding

- Group APIs into **products** by audience (internal, partner, public, agent) with their own access policy, quotas and terms.
- Every API is registered with: name, version, business domain, owner, support team, classification and lifecycle status, plus AI metadata where relevant (agent-accessible, risk classification).
- Publish the OpenAPI definition, usage guidance and examples to a **developer portal** or API catalogue.
- Consumer onboarding is a controlled process: each consumer application is registered with an owner and purpose and receives its own credentials or identity; shared consumer credentials are prohibited.

## 4. Security policies

| Control | Standard |
|---|---|
| Authentication | Validate OAuth 2.0 / OpenID Connect tokens (issuer, audience, expiry, scopes) at the gateway; workload identity for service-to-service |
| Subscription keys / API keys | Identify and meter consumers only — never the sole authentication for sensitive data |
| Authorisation | Coarse-grained scope checks at the gateway; fine-grained business authorisation in the service |
| Transport | TLS 1.2+ everywhere; mutual TLS for high-trust partners where appropriate |
| Back-end credentials | Gateway authenticates to back ends with its workload identity or secrets from the secrets store, never inline values |
| Input protection | Payload size limits, schema/content validation where practical, CORS restricted to known origins |
| Headers | Strip internal headers and server banners from responses |

Anonymous production APIs are prohibited unless explicitly approved as public, read-only and rate-limited.

## 5. Traffic management

- Apply **rate limits** (per consumer, per time window) and **quotas** (per product) to protect back ends and ensure fairness; return `429 Too Many Requests` with `Retry-After`.
- Set timeouts appropriate to the back end; long operations return `202 Accepted` and move to asynchronous processing.
- Use caching only for non-sensitive, cacheable responses with explicit TTLs.
- Use circuit breaking or back-end health checks where the platform supports them.

## 6. Versioning and lifecycle

- Version in the URI (`/api/v1/...`) consistent with *REST API Standards*; manage versions and revisions in the gateway.
- Lifecycle: **Design → Published → Deprecated → Retired**. Deprecation announces a retirement date and replacement, and signals it via response headers (e.g. `Deprecation`, `Sunset`) and the portal.
- Track consumers per version so retirement can be planned and communicated.

## 7. Observability

- Generate or preserve a correlation ID at the gateway and forward it to back ends.
- Log request metadata (consumer, operation, status, latency, size) — not sensitive payloads or tokens.
- Monitor availability, latency percentiles, error rates, throttling and quota usage per API and per consumer; alert on anomalies.
- Feed security-relevant events (auth failures, policy violations) into the SIEM.

## 8. Delivery (APIOps)

- API definitions and policies live in source control and are deployed via CI/CD (e.g. platform extractors/publishers, Terraform, Bicep, decK for Kong, Apigee Maven/CLI tooling).
- Pipelines lint the OpenAPI definition (e.g. Spectral), check for breaking changes, and run contract and security tests before promotion.
- No manual changes in production portals; drift is detected and corrected.

## 9. AI agents as consumers

- Agents are onboarded like any other consumer: unique identity, owner, approved purpose, classification.
- Grant explicit, least-privilege scopes (e.g. `customer.read`, not `customer.*`) and separate products for agent-accessible action APIs.
- Apply tighter rate limits to agents, and capture agent identity, user context and correlation ID on every request.
- Action APIs exposed to agents support audit logging, business approval rules and human escalation.
- Where the platform offers AI gateway features (token limits, model routing, prompt/response logging, content safety), apply them to model endpoints consistently.

## 10. Ownership and support

Each API has a business owner, technical owner and support team. The platform team owns gateway infrastructure, shared policies and the portal; API teams own their API definitions, back ends and consumer communication.

## Review questions

- Will every API in this solution be published through the gateway, and can back ends be reached only via the gateway?
- Which product(s) and audiences will each API be exposed to, and how are consumers onboarded and approved?
- How are tokens validated at the gateway, and which scopes does each consumer receive?
- Are any API keys or subscription keys being treated as the only authentication for sensitive operations?
- What rate limits, quotas and timeouts apply, and how does the back end behave when throttled?
- How is the gateway configuration (APIs, policies, products) defined as code and promoted between environments?
- What is the versioning approach, and how will consumers be notified and migrated when a version is deprecated?
- Is a correlation ID generated or preserved at the gateway, and what is logged (and deliberately not logged)?
- Is any business logic or orchestration being placed in gateway policies that belongs in a service?
- If AI agents call these APIs, what identity, scopes, rate limits, approval rules and audit trail apply?
