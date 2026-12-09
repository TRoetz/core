# Data Governance

Data governance defines how the organisation manages, protects, classifies, shares, retains and derives value from its information assets. It is a business governance function – not only a technology discipline – that establishes accountability for information across its lifecycle.

Its aim is information that is trusted, accurate, secure, discoverable, compliant, correctly classified and retained, used responsibly, and fit for reporting, decision making, analytics and AI. It underpins Systems of Record, master data, lineage, information governance, the data platform, BI, collaboration, integration, enterprise search and AI services.

## Principles

- **Ownership** – every information asset has an identified owner with decision authority and accountability for quality and compliance. No business-critical information is unowned.
- **Information as an enterprise asset** – managed with the same discipline as financial and physical assets, and expected to deliver measurable value.
- **Govern once, reuse many** – govern centrally and reuse; avoid duplicate repositories, definitions and inconsistent datasets.
- **Security and privacy by design** – controls apply from creation to disposal, not bolted on after go-live.
- **Transparency and traceability** – users can find out where information came from, who owns it, how it was transformed, who consumes it and whether it suits their purpose.

## Roles

**Data owner** (a business role – never wholly delegated to IT, vendors, contractors or project teams) is accountable for definitions, governance decisions, quality expectations, security and privacy requirements, sharing, retention, usage policy and compliance. The owner approves access rules, sharing arrangements, quality standards and retention, escalates risks and resolves ownership disputes.

**Data steward** manages quality and governance day to day: metadata, quality monitoring, validation rules, classification, issue investigation, audit support and the business glossary.

## Data quality

Critical information assets have defined quality requirements across six dimensions – **completeness, accuracy, consistency, timeliness, uniqueness, validity** – with measurable KPIs (duplicate rates, missing fields, exceptions, validation and reconciliation failures) reported regularly to data owners.

## Access approval

- Least privilege: users get only what their role needs.
- Requests state business justification, classification, role requirement, duration and owner approval.
- Access is reviewed periodically (quarterly/annual, on role change, and for vendors).
- **AI must not access information the requesting user cannot access.** Security trimming is enforced for AI assistants, AI search, RAG platforms and agents.

## Classification

Classification defines sensitivity and handling, and travels with information wherever it is stored, replicated, transformed or consumed. A single taxonomy should apply across the productivity suite, collaboration platform, email, data platform, data products, BI, integration platforms and AI knowledge repositories.

| Level | Examples | Characteristics |
|-------|----------|-----------------|
| Open | Published reports, website content, open data, public policies | Publicly shareable; negligible impact if disclosed |
| Internal | Procedures, team documentation, operational guidance | Limited external sharing; low impact |
| Sensitive | Procurement activity, internal planning, vendor commercial discussions | Controlled distribution; extra handling |
| Confidential | Employee, financial, negotiation or investigation information | Significant impact; strong access controls |
| Restricted | Security investigations, identity and privileged access data, legal privilege, critical infrastructure, emergency management | Strict approval, extra monitoring, enhanced protection |

## Sharing

Share through approved capabilities – APIs, event streams, data products, the collaboration platform, governed data-platform sharing. Every sharing arrangement considers classification, ownership, privacy, security, contractual and regulatory obligations. **External sharing** additionally requires business approval, security assessment, classification review and clear vendor accountability.

## Retention and disposal

Retention follows applicable privacy and records legislation, legal and regulatory obligations, business need and information management policy. Each requirement defines retention period, trigger event, archive and disposal rules, and should be automated (e.g. retention labels in the governance platform) using categories such as general business, contract, financial, personnel and regulatory records.

Information is not kept indefinitely without justification. Disposal must be approved, auditable, repeatable and policy compliant, with secure deletion, archive verification, an audit trail and approval workflow.

## Data products

A data product is a governed, reusable business dataset (e.g. customer, property, asset, supplier). Each has a product owner, data owner, steward, quality measures, access controls, a defined consumption method (API, share, semantic model), a classification, and is discoverable in the data catalog.

## Issues and audit

Governance issues – quality problems, ownership disputes, classification errors, metadata and lineage gaps, security concerns – are logged, tracked and assigned to owners, stewards, service owners or governance forums, with escalation to leadership when critical.

Evidence is kept of ownership, classification, access approvals, sharing, retention and disposal decisions, quality reviews and AI consumption, to demonstrate policy, regulatory, security and AI governance compliance.

## AI

Every AI-enabled solution identifies its source systems, data owners, classifications, lineage, grounding datasets, embeddings and vector indexes, retention requirements and the accountable human. The organisation must know which data AI uses, who approved it, whether classification and security trimming are preserved, and whether outputs are grounded in authoritative sources. **AI-generated content never becomes an authoritative source of truth.**

## Governance platform

A data catalog / governance platform (e.g. Microsoft Purview, Collibra, Informatica, Alation) provides cataloguing, glossary, SoR and master data registers, lineage, classification, sensitivity and retention labels, data product discovery and AI knowledge governance across the flow:

```text
Systems of Record → Integration platform → Data platform → Data products → BI → AI
```

It exposes and enforces governance; it does not replace ownership.

## Target state

Every domain owned; every asset classified and discoverable; every report traceable to an authoritative source; every data product accountable; every AI solution grounded in governed data; every access and sharing decision auditable; every retention rule enforced.

## Review questions

1. Who is the business data owner for each information asset the solution creates or consumes, and have they approved its use?
2. What classification applies to each dataset, and how is it enforced technically in each component?
3. How is access requested, approved, time-limited and periodically reviewed, including for vendor and service accounts?
4. If AI is used, how is security trimming enforced so the AI cannot reveal data the user is not entitled to see?
5. What quality dimensions and KPIs will be measured, where are they reported, and who acts on them?
6. What retention period and trigger apply, and how will retention and disposal be automated and evidenced?
7. Is any data shared externally? Where are the business approval, security assessment and classification review recorded?
8. Does the solution publish a data product? Who is its product owner, steward and consumption interface, and is it catalogued?
9. Which approved sharing mechanism is used instead of ad-hoc extracts or file drops?
10. What audit evidence (access, sharing, retention, disposal, AI consumption) will the solution produce?
11. How will governance issues found during delivery or operation be logged and escalated?
