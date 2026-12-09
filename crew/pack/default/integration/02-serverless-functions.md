# Serverless Functions Standards

Serverless functions (e.g. Azure Functions, AWS Lambda, Google Cloud Run functions, OpenFaaS/Knative) are the preferred compute for event-driven processing, API back ends, integration workloads, automation and lightweight business services. They implement governed business and integration logic — they are not an unmanaged scripting platform.

Functions must be consistent, secure, observable, testable, supportable and production ready.

## 1. Architecture principles

- **Stateless first** — keep business state in databases, storage or the message broker, never in runtime memory.
- **Event-driven by default** — triggered by HTTP requests, broker messages, routed events, queues or timers.
- **Small and focused** — one business responsibility per function (*Create customer*, *Publish property event*), not an entire ERP integration suite.
- **Observable and secure by default** — logs, metrics, traces and correlation IDs; workload identity, a secrets store and private connectivity where applicable.

## 2. Runtime and language

- Use a current, vendor-supported **long-term-support** runtime for new work; pick one primary language for the platform team.
- A secondary language (commonly Python for data, AI and automation) may be approved for specific workloads.
- No deprecated or end-of-life runtimes, and no preview runtimes in production.

## 3. Hosting model

| Option | Suits |
|---|---|
| Dedicated / premium serverless plan (pre-warmed, network integrated) | Business-critical APIs and integrations, low latency, private networking |
| Container platform (e.g. Azure Container Apps, AWS Fargate, Cloud Run, Kubernetes) | Advanced or containerised workloads, AI services, long-running work |
| Pay-per-execution consumption plan | Light, non-critical workloads and utilities |

Choose on cost, availability, connectivity, scaling and supportability. Business-critical workloads generally should not rely on cold-start-prone consumption plans.

## 4. Project structure

Keep a consistent layout and keep business logic out of the trigger:

```text
src/
  Functions/        # thin triggers
  Services/         # business logic
  Contracts/        # DTOs, schemas
  Domain/
  Infrastructure/   # repositories, API clients
  Configuration/
  Middleware/
tests/
```

```text
Function trigger -> Business service -> Repository / API client
```

Anti-pattern: a trigger containing 1,500 lines of logic.

## 5. Dependencies

Dependencies must be supported, actively maintained, version-pinned and security scanned (e.g. Dependabot, Renovate, Snyk, pipeline scanners). Pull only from official registries or approved internal mirrors.

## 6. Configuration

Externalise all configuration: a configuration service or environment variables for settings, the secrets store for secrets. Never put secrets, passwords or API keys in code, repositories or config files.

## 7. Workload identity

Functions use the platform's workload identity to reach the secrets store, storage, broker, databases and search/AI services. No shared accounts, embedded secrets or hard-coded credentials.

## 8. Logging and correlation

- Log startup, requests, business events, warnings, errors and dependency calls.
- Use structured logs with context, e.g. `{"correlationId":"123","customerId":"456","event":"CustomerCreated"}` — never just "Something failed".
- A correlation ID is created at ingress, flows unchanged through APIs, functions, messages, workflows, databases and AI services, and is never replaced mid-flow.
- Send telemetry to the central observability platform (e.g. OpenTelemetry into Application Insights, CloudWatch, Cloud Logging or Grafana), with security events reaching the SIEM.

## 9. Retries and error handling

- Retries are deliberate: exponential backoff (e.g. 5s, 15s, 45s) with a cap; avoid retry storms.
- Distinguish **functional errors** (validation, business rules — handle gracefully, do not retry) from **technical errors** (network, outages — retry, then fail safely).
- Messaging workloads must use a dead-letter queue.
- Failures are logged with correlation ID and enough context to support.

## 10. Health checks

Expose liveness (is it alive?), readiness (can it process work?) and dependency health (database, broker, secrets store, downstream APIs) where applicable.

## 11. Testing

| Test | Expectation |
|---|---|
| Unit | Mandatory |
| Integration | Strongly recommended |
| Contract | Required for APIs and message contracts |
| Performance | Required for high-volume services |

Tests run automatically in the pipeline; critical services keep measurable coverage.

## 12. Deployment

- CI/CD (e.g. GitHub Actions, GitLab CI, Azure Pipelines) with infrastructure as code (e.g. Terraform, Bicep, CloudFormation, Pulumi).
- Promote through environments (dev → test → UAT/staging → prod).
- Pipelines include security scanning, automated tests, approval gates and rollback.

## 13. Security and networking

Business-critical functions support private networking (VNet/VPC integration, private endpoints, private DNS), authenticated endpoints, monitoring and audit logging.

## 14. AI and agent execution

Functions often execute actions for AI agents: `AI agent -> API gateway -> Function -> Business service`. Such functions validate requests, use workload identity, record the agent identity and log every action. Agents must not reach databases directly or call unprotected function endpoints.

## 15. Support and lifecycle

Every function app has a business owner, technical owner, support team and escalation path. Critical integrations have runbooks and recovery procedures. Support has visibility of health, errors, performance and dependencies. Review runtime versions, dependencies, security status and usage at least annually.

## Review questions

- Does each function have a single, clearly named business responsibility, with logic separated from the trigger?
- Is the function stateless, and where is any business state stored?
- Which hosting model was chosen, and does it meet the latency, cold-start, networking and cost needs of this workload?
- Is the runtime a supported LTS version, and who tracks its end-of-life date?
- How does the function authenticate to its dependencies — is any secret or connection string held in code or app settings?
- What is the retry policy, how are functional vs technical errors handled, and where do poison messages go?
- Are structured logs, traces and a propagated correlation ID in place, and do alerts reach the support team?
- What unit, contract, integration and performance tests run in the pipeline before promotion?
- Is all infrastructure defined as code, and how is a bad deployment rolled back?
- If AI agents can trigger this function, how are their requests validated, authorised and audited?
- Who owns and supports the function app, and do runbooks exist for its failure modes?
