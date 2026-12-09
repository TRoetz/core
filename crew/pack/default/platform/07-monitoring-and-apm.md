# Monitoring and APM

Monitoring and observability give the operational visibility needed to run, support, secure, troubleshoot and improve digital services. **A service that cannot be observed cannot be supported**, so monitoring is a core architectural requirement, not an operational add-on.

At any time we should be able to answer: Is the service healthy and available? Is performance acceptable? Are integrations working? Are users having problems? Is it secure? Is AI behaving correctly? What changed? Where did the transaction fail? Who is responsible?

These standards apply to cloud, on-premises and hybrid infrastructure, data and reporting platforms, APIs, integrations, databases, AI platforms, collaboration suites and partner platforms.

## Principles

- **Observable by default** — every production service emits telemetry. Mandatory.
- **End-to-end visibility** — user → application → API → integration → database → report → AI service; every hop is observable.
- **Correlation first** — every transaction is traceable across all participating services.
- **Ownership matters** — every alert has an owner, a support team and a response process.
- **Metrics before dashboards** — dashboards are built from governed telemetry, not manual observation.
- **AI requires monitoring** — AI is monitored like any other application, plus AI-specific measures.

## Observability architecture

```text
Application (instrumented, e.g. OpenTelemetry SDK)
      │
      ▼
APM / tracing backend
      │
      ▼
Cloud monitoring (metrics, alerts)
      │
      ▼
Central log store
      │
      ▼
SIEM / dashboards / reporting
```

…integrated with infrastructure and network monitoring, hybrid orchestration, service management (ITSM) and AI monitoring.

Example tooling: Azure Monitor + Application Insights + Log Analytics; AWS CloudWatch + X-Ray; Google Cloud Operations; or open source (OpenTelemetry, Prometheus, Grafana, Loki, Tempo, Jaeger). Commercial options include Datadog, New Relic, Dynatrace and Elastic.

## Platform monitoring

All supported cloud resources (functions, workflow services, web apps, containers, VMs, storage, databases, messaging, API gateways, AI services) must enable diagnostic logging, send metrics to the monitoring platform and participate in alerting. Monitoring configuration is deployed as infrastructure-as-code wherever possible.

## Application performance monitoring (APM)

Enable APM for APIs, functions, web applications, container apps and integration services. Applications emit request, dependency, performance, failure and **business** telemetry — e.g. "order submitted", "invoice generated", "customer created", "application approved".

## Central log store

A central log workspace (owned by the management/platform function) stores logs, metrics, traces, diagnostics and security events from APM, cloud monitoring, posture tooling, SIEM, API gateways, messaging, data platforms and AI platforms. Standardise on one query language for operational analysis.

## Infrastructure and network monitoring

An infrastructure monitoring tool (e.g. PRTG, Zabbix, Nagios/Icinga, SolarWinds, Prometheus exporters) covers servers, storage, network devices, WAN links, VPNs, firewalls, data centres and hybrid infrastructure. Cloud telemetry complements it, and its data should be consumable by reporting and AI-assisted operational insights.

## Metrics

| Category | Examples |
|----------|----------|
| Platform | CPU, memory, storage, network utilisation |
| Application | Requests per minute, response time, error rate, queue depth |
| Business | Requests processed, cases closed, invoices generated, customer requests received |
| AI | Prompt volume, response time, token usage, grounding success rate |

## Distributed tracing and correlation IDs

A single trace should follow a business transaction end-to-end, e.g. website → API → message broker → function → ERP. This speeds troubleshooting and reduces mean time to recovery.

- Generate a correlation ID at the point of entry for every business transaction (prefer W3C Trace Context `traceparent`).
- Propagate it unchanged through APIs, message brokers, functions, workflow services, databases and AI services.
- Include it in every log entry so support teams can trace requests, failures, latency and AI interactions.

## Alert ownership

Every alert defines owner, service owner, support team, escalation path and severity. **Alerts without owners are not deployed.**

| Severity | Meaning |
|----------|---------|
| Critical | Immediate business impact |
| High | Service degradation |
| Medium | Operational issue |
| Low | Informational |

## Dashboards

| Type | Audience / content |
|------|--------------------|
| Executive | High-level service health |
| Operational | Availability and incidents |
| Technical | Detailed telemetry and diagnostics |
| AI | AI platform health and usage |

Every dashboard identifies its owner, data source, refresh frequency and support contact.

## Log retention

Retain operational, security, audit, AI activity and platform logs long enough for incident investigation, security monitoring, audit and compliance. Align retention with information governance, security standards and regulatory obligations, balanced against storage cost (e.g. hot vs archive tiers).

## AI usage monitoring

Traditional APM is not enough. Track prompt volume, response time, token consumption, AI cost, model utilisation, user adoption and failure rates. For AI assistants, also monitor usage patterns, adoption, content access and security events.

## AI quality monitoring

Monitor quality, not just availability:

| Indicator | Question |
|-----------|----------|
| Grounding success | Did the response use approved sources? |
| Citation success | Were sources referenced? |
| Hallucination rate | Did unsupported information appear? |
| User feedback | Was the output useful? |
| Knowledge coverage | Were authoritative sources available? |

Use these to identify failed prompts, missing knowledge, incorrect answers and knowledge gaps.

## Data platform monitoring

- **Data warehouse / lakehouse** — pipeline (ETL/ELT) failures, compute utilisation, data product availability, query performance, capacity.
- **Semantic models and reports** — report usage, refresh failures, model health, gateway performance.

## Target state

Every service is observable, traceable, measurable and governed; every transaction is traceable end-to-end via correlation IDs; every alert has an owner; every AI interaction is measurable; and all platforms participate in one enterprise observability model.

## Review questions

1. What telemetry (logs, metrics, traces, business events) will each component emit, and where will it be stored?
2. How is the correlation ID created at entry and propagated through every API, message, function and database call?
3. What are the key health and performance indicators (SLIs/SLOs) for the service, and how are they measured?
4. Which business events will be instrumented so the business outcome — not just the infrastructure — is visible?
5. What alerts will be created, and does each have an owner, support team, severity and escalation path?
6. Is monitoring configuration (diagnostics, alerts, dashboards) deployed as infrastructure-as-code?
7. Which dashboards are needed (executive, operational, technical, AI), and who owns them?
8. What log retention periods apply, and do they meet audit, security and regulatory requirements at acceptable cost?
9. How are dependencies outside the cloud (on-premises, network, SaaS, partners) monitored?
10. If AI is used, how are usage, cost, token consumption and answer quality (grounding, citations, hallucinations, feedback) monitored?
11. Has the support team confirmed they can diagnose a failed transaction using the provided telemetry before go-live?
