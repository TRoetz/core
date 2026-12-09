# Solution Design

A solution design (high-level design, HLD) explains how business needs become a secure, supportable and governed technology solution. It links business outcomes and capabilities to applications, data, integrations, security, infrastructure, operations and any AI use.

**Applies to:** new solutions, significant enhancements, platform and SaaS implementations, integration and data platforms, AI solutions and vendor-delivered work. Every material initiative should have an approved HLD before build starts. Use the *Technical Solution Design* template.

## Principles

- **Outcome first** — technology serves a stated business outcome, not the other way round.
- **Service-oriented** — align to business services and capability owners rather than organisational silos.
- **Simplicity** — prefer the simplest architecture that meets the requirements.
- **Reuse before build** — evaluate existing platforms and capabilities first.
- **Governance by design** — security, data, ownership and cost are designed in, not added later.
- **AI ready** — consider how data and services could be safely consumed by AI in future.

## Purpose and audience

The HLD is the basis for design review, security review, procurement, vendor engagement, delivery and operational readiness. Its readers range from sponsors and service owners to engineers, operations, security and vendors, so it must answer plainly: why the solution exists, what problem it solves, how it fits the wider estate, what technology it uses and what risks remain.

## What a solution design covers

| Area | Must document |
|------|---------------|
| Business outcomes | Drivers, strategic alignment, success measures, expected benefits. Technical outcomes alone are not enough. |
| Scope | In scope (features, processes, systems, integrations, data domains) and explicitly out of scope. |
| Stakeholders | Sponsor, service/business/product owners, architecture, security, data owners, operations, vendors — identified early. |
| Current state | Existing applications, integrations, processes, data stores, identity and hosting models. |
| Target state | Target applications, integrations, data, security, hosting and operating model, aligned to enterprise standards. |
| Business capabilities | Capabilities supported, their owners and how the solution contributes, mapped to the organisation's capability model. |
| Ownership | Business, service, technical and data owners plus support team. Unowned services are not acceptable. |
| Diagrams | Context, logical, physical/deployment, integration and data flow views; consistent and maintained. |
| Data architecture | Systems of record, ownership, classification, flows, data products, retention, lineage. |
| Integration architecture | APIs, events, messaging, file transfer, change data capture, batch, orchestration — using approved patterns (see *Integration Design*). |
| Security and privacy | Authentication, authorisation, encryption, network security, logging, privacy controls, information classification — defined before implementation. |
| Identity | Single sign-on via the identity provider, federation, conditional access, workload/managed identities for services. |
| Infrastructure | Cloud platform accounts/subscriptions, landing zone, networking, compute, storage, monitoring, DR — provisioned as infrastructure as code. |
| AI usage | Where AI is used (search, retrieval-augmented generation, assistants, agents, ML models); purpose, owner, information sources, prompt and security controls, human approval points, risk classification. AI needs explicit review. |
| Availability | Targets, SLA/SLO, RPO and RTO (e.g. 99.9%, 4-hour RTO, 15-minute RPO). |
| Observability | Logging, metrics, tracing, alerts, dashboards (e.g. a cloud-native monitoring service, an APM tool, a SIEM). |
| Support model | Support team, escalation path, vendor dependencies, procedures, runbooks — agreed before production. |
| Cost model | Hosting, licensing, data, AI consumption, operations and support; revisited through the lifecycle. |
| Risks | Delivery, security, operational, vendor, data, AI and financial risks, each with impact, likelihood, mitigation and owner. |
| Decisions | Significant choices (technology, pattern, hosting, data platform, AI platform) recorded as ADRs. |
| Transition | Migration, parallel running, data migration, user transition, training, operational readiness — minimising disruption. |
| Decommissioning | Applications, integrations, databases, infrastructure, licences and contracts retired or affected — planned from the start. |

## Completeness checklist

- [ ] Business outcomes, scope and stakeholders defined
- [ ] Current and target state documented with diagrams
- [ ] Data and integration architecture documented; ownership defined
- [ ] Security, privacy and identity assessed
- [ ] Support model, monitoring and availability targets defined
- [ ] AI usage, risks and human approval points identified (or "no AI" stated)
- [ ] Risks, decisions (ADRs), transition plan and decommissioning impacts documented

A complete HLD is the primary artefact for review decisions, delivery governance and long-term service ownership. Every solution should be business aligned, secure, supportable, observable, cost aware and AI ready.

## Review questions

1. What business outcome does this deliver, and how will we measure success after go-live?
2. Who are the named business, service, technical and data owners, and who supports it out of hours?
3. What is explicitly out of scope, and who has agreed to that?
4. Did we check whether an existing platform or capability could meet this need before building or buying something new?
5. Which system is the system of record for each key data entity, and how is that data classified?
6. What availability, RPO and RTO does the business actually need, and has the cost of meeting them been accepted?
7. How do users and services authenticate, and are any shared credentials or long-lived secrets still required?
8. Is AI used anywhere in the solution, what can it act on, and where is a human required to approve?
9. What are the build and ongoing run costs, including licensing and consumption-based charges?
10. How will we cut over from the current state, and what is the rollback plan if it goes wrong?
11. What existing systems, integrations, licences or contracts will be retired, and when?
12. Which decisions in this design are significant enough to need an ADR?
