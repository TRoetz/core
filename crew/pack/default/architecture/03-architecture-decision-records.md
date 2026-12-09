# Architecture Decision Records

An Architecture Decision Record (ADR) is a short, traceable record of one significant architecture decision: why it was needed, what was chosen, which alternatives were rejected, what assumptions applied and what consequences and risks were accepted. ADRs preserve the reasoning that is otherwise lost through staff changes, vendor transitions, project closure, restructures and technology change. They are part of the permanent record for a service and live alongside its designs and code. Use the *Architecture Decision Record* template.

## When an ADR is required

Write an ADR when a decision:

- affects enterprise architecture or multiple systems
- creates a long-term dependency or significant technical debt
- introduces a new technology, platform or integration pattern
- changes a system of record or the security architecture
- introduces AI capabilities
- adds notable operational complexity

Typical examples: adopting an API gateway or message broker, choosing a data platform or database technology, selecting a workflow/orchestration engine, choosing an AI model provider, retrieval architecture or agent framework, landing zone design. Minor implementation choices usually do not need an ADR.

## Principles

- **One decision per ADR.**
- **Concise but complete** — lightweight, yet enough for a newcomer to understand.
- **Immutable history** — superseded ADRs remain available; a new ADR replaces an old one rather than editing it.
- **Traceable** — linked to solution designs, reviews, projects, services and platforms.
- **Reviewable** — written to support future reviews.

## Identifier

Give every ADR a unique, never-reused identifier, e.g. `ADR-0001` or `ADR-2026-001`.

## Contents

| Section | Guidance |
|---------|----------|
| Context | Business drivers, current situation, constraints, strategic drivers, risks, assumptions. Describe the problem, not the answer. |
| Decision | One explicit outcome, e.g. "Adopt a managed message broker with topics for enterprise event distribution." |
| Status | Lifecycle value kept current (see below). |
| Options considered | All meaningful options (e.g. managed broker, self-hosted broker, point-to-point APIs), each with benefits, limitations, risks and costs. Rejected options are valuable context. |
| Rationale | Objective, evidence-based reasons: strategic fit, business outcomes, operational, security and cost considerations. |
| Consequences | Both positive (simpler operations, scalability, less debt, better security) and negative (vendor dependency, licensing, new skills, migration cost). |
| Risks | Technical, security, data, operational, financial, vendor and AI risks with impact, likelihood, mitigation and owner. |
| Security and privacy | Effects on authentication, authorisation, encryption, secrets, network, classification, privacy, audit and compliance; review with security specialists where relevant. |
| AI implications | Effects on AI search, retrieval, agents, knowledge sources, prompt and model governance, human approval, responsible AI — considered even when AI is not an immediate need. |
| Owner | Accountable ADR owner, plus architecture reviewer, service owner and sponsor where applicable. The owner maintains status and records supersession. No unowned ADRs. |
| Review trigger | At least one event that should prompt re-evaluation: end of life, major upgrade, security incident, regulatory change, new requirement, significant cost or vendor change, ownership change. |
| Relationships | Links to solution, integration, security and data designs, standards, principles and review decisions. |

## Status lifecycle

| Status | Meaning |
|--------|---------|
| Draft | Being written |
| Proposed | Under evaluation |
| Approved | Formally accepted |
| Implemented | Put into effect |
| Superseded | Replaced by a later ADR (link it) |
| Rejected | Not pursued |
| Retired | No longer relevant |

Typical flow: identify → review → approve → implement → periodically revisit → supersede or retire.

## Storage

Keep ADRs centrally discoverable and version controlled next to architecture artefacts, e.g. a `docs/adr/` folder with files such as `ADR-0001-message-broker.md`, or ADR pages under the relevant feature in the workspace.

## Completeness checklist

- [ ] Context, clear decision and status recorded
- [ ] Alternatives, rationale and consequences documented
- [ ] Risks, security, privacy and AI implications assessed
- [ ] Owner and review trigger set
- [ ] Related artefacts linked; stored in the agreed location

## Review questions

1. Is this one decision, or several that should be split into separate ADRs?
2. What problem forced this decision now, and what happens if we defer it?
3. Which realistic alternatives were considered, including "do nothing" or reusing something we already have?
4. What evidence (spike, benchmark, cost estimate, reference) supports the chosen option?
5. What are we giving up — what lock-in, licensing, skills or migration costs are we accepting?
6. Does this change our security, privacy or data classification posture, and has a security specialist reviewed it?
7. Does this decision constrain or enable future AI or agent use of the system?
8. Who owns this ADR and will keep its status current?
9. What event should cause us to revisit this decision?
10. Does it supersede or conflict with an existing ADR or standard, and are those linked?
