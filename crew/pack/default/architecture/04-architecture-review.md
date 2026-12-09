# Architecture Review

Architecture review gives proportionate, structured assurance across a solution's lifecycle. Its aim is not paperwork; it is to keep solutions aligned with business outcomes and with architecture, security, data, integration, AI and technology standards, so they are fit for purpose, secure, supportable, cost effective and operationally viable.

**Applies to:** new applications, significant enhancements, SaaS, integrations, platform, data, AI and agent solutions, infrastructure and vendor-delivered work.

## Principles

- **Engage early** — late review drives rework, cost, delivery risk and technical debt.
- **Risk-based** — review effort scales with risk; not everything needs every stage formally.
- **Outcome aligned** — every review asks whether the solution still serves its business outcome.
- **Standards based** — assess against agreed architecture, engineering, security, data and AI standards.
- **Transparent** — decisions and outcomes are recorded and traceable.
- **Extra care for AI** — AI-enabled solutions get additional controls.

## Review lifecycle

```text
Concept → Options → High-level design → Detailed design → Pre-production conformance → Post-implementation
```

Not every stage needs a formal design authority session, but each applicable stage should be documented.

| Stage | Purpose | Key inputs | Possible outcomes |
|-------|---------|------------|-------------------|
| Concept | Validate the problem, strategic fit, capability impact, ownership, sponsorship and feasibility before design starts. Ask: does a similar capability already exist? | Problem statement, business case, scope, stakeholders, assumptions | Proceed, revise, reject, merge with existing initiative |
| Options | Compare approaches: technology, vendor, build vs. buy, integration, data, hosting, AI. Evaluate business and technical fit, security, supportability, cost, vendor and AI risk. | Options and cost assessment, risk assessment, initial views | Preferred option, rejected options, recommendations, ADRs required |
| High-level design | Validate the target architecture across business, application, data, integration, security, infrastructure and AI. | HLD, diagrams, ownership, data/integration/security/infrastructure design, risks | Approved, approved with conditions, rework, escalate to design authority |
| Detailed design | Confirm implementation design is complete and still aligned: security controls, integrations, support, observability, DR, AI controls. | Detailed, integration, data, infrastructure and security designs; ADRs; API specs and event contracts | Approved, amendments required, further reviews required |
| Pre-production conformance | Verify what was built matches what was approved, and that the service is operationally, support, DR and AI-governance ready. Material deviations need approval. | Implemented solution, test and security evidence, operational docs, deployment plan, ADRs | Production approval, conditional approval, remediation, deployment hold |
| Post-implementation | After an agreed operating period, check benefits, architecture effectiveness, performance, security, AI behaviour, cost and lessons learned. | Production metrics, incidents, cost, support and user feedback | Success confirmed, improvements, new ADRs, roadmap actions |

## Design authority

A cross-discipline design authority (typically enterprise, solution, security, data and integration architecture, platform engineering and service owners) reviews significant designs, technology selections, standards exceptions, major risks and significant AI implementations. Its decisions are recorded and retained.

## Standards compliance and exceptions

Each review rates compliance with principles and security, data, integration, engineering and AI standards as **compliant**, **partially compliant** or **exception required**. An exception must state the standard affected, business reason, risk, mitigation, owner and review date, and needs approval.

## AI risk and control assessment

Every AI-enabled solution (e.g. generative AI services, AI search, retrieval-augmented generation, assistants, agents, ML platforms, AI-assisted decisions) needs a documented AI risk and control assessment before production. It covers business purpose, information sources, data classification, security and privacy controls, prompt and model governance, agent governance, human approval, explainability, monitoring, cost controls and responsible AI.

| Risk level | Description |
|------------|-------------|
| Low | AI assists users but cannot take actions |
| Medium | AI influences operational decisions |
| High | AI performs or recommends material business actions |
| Critical | AI could affect public-facing services, regulatory decisions or sensitive information |

Controls scale with risk: human-in-the-loop approval, restricted agent actions, audit logging, prompt governance, model evaluation, retrieval validation, security testing and AI monitoring.

## Review deliverables

Each review records its outcome, risks, conditions, exceptions, ADRs required, remediation actions and approval evidence, retained in the agreed architecture repository (e.g. pages under the feature).

## Completeness checklist

- [ ] Concept: outcome, strategic fit and ownership confirmed
- [ ] Options: assessed, preferred option chosen, ADRs identified
- [ ] HLD: complete, diagrams and risks reviewed
- [ ] Detailed design: integration and security design reviewed
- [ ] Pre-production: implementation, operational and support readiness confirmed
- [ ] Post-implementation: benefits and lessons recorded, follow-ups raised
- [ ] AI: usage identified, risk assessed, controls and human approval documented

## Review questions

1. Which lifecycle stage are we at, and which earlier stages were completed or consciously skipped?
2. Given the risk and size of this work, what level of review is proportionate, and does it need the design authority?
3. Does an existing capability already solve this, and was that checked at concept stage?
4. Which standards does the design not fully meet, and is there an approved exception with an owner and review date?
5. What conditions from earlier reviews are still open, and who is closing them?
6. Does what is being deployed match the approved design, and if not, who approved the deviations?
7. Are monitoring, runbooks, support handover and DR tested and ready before go-live?
8. What AI risk level applies, and what evidence shows the required controls are in place?
9. What would make us put a deployment hold on this release?
10. When will the post-implementation review happen, and which metrics will show whether the benefits were realised?
11. Where are review outcomes, conditions and approvals recorded so they can be audited later?
