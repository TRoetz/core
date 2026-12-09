# Master Data Ownership

Master data is the set of core business entities shared across many systems, processes, reports, integrations and AI capabilities – customers, properties, assets, employees, suppliers, locations, contracts, service request types and regulated entities.

It is distinct from **transactional data**, which records events over time (invoices, purchase orders, applications, work orders, payments). Transactions reference master data.

Poorly governed master data causes duplicates, conflicting information, integration and reporting problems, poor customer experience, weak AI grounding and costly reconciliation. This standard makes sure authoritative entities are governed consistently, however many systems consume them.

## Principles

| Principle | Description |
|-----------|-------------|
| Single source of authority | Many systems may hold copies; only one creates and maintains the authoritative version. |
| Business accountability | Master data is a business asset. Ownership sits with the business – not IT, projects, vendors or platforms. |
| Enterprise reuse | Share master data through approved interfaces rather than recreating it in each system. |
| Quality first | Governance and validation strength match business criticality. |
| Technology independence | Ownership of a domain survives platform replacement. |

## Typical master data domains

| Domain | Examples |
|--------|----------|
| Customer | Individuals, businesses, organisations, community groups |
| Property | Identifiers, addresses, land parcels, legal descriptions |
| Asset | Infrastructure, buildings, fleet, technology assets |
| Employee | People, positions, teams, roles, organisation structure |
| Supplier | Vendors, consultants, contractors |
| Contract | Contracts, statements of work, procurement agreements |
| Location | Facilities, depots, sites, GIS identifiers |
| Service request | Request types, channels, service categories |

## Authoritative source

Each domain defines one authoritative source responsible for creation, validation, maintenance and retirement of records. It is the trusted version for reporting, integration, analytics, AI and operations, and it is recorded in the System of Record register.

| Domain | Authoritative source |
|--------|----------------------|
| Customer | *e.g. CRM platform* |
| Employee | *e.g. HR system* |
| Supplier | *e.g. ERP / finance system* |
| … | *to be defined* |

## Roles

- **Data owner** – a business leader with authority to decide on the domain; accountable for governance, quality, definitions, business rules, security, regulatory obligations and sharing approvals. Cannot be a vendor.
- **Data steward** – day-to-day guardian of quality: monitors quality, manages metadata, resolves issues, maintains standards, supports audits and coordinates stakeholders.

## Golden records, matching and survivorship

A **golden record** is the most complete, accurate and trusted version of an entity. It may come from a single owning source or from an MDM process combining matching and survivorship. Golden records must be unique, accurate, auditable, traceable, owned and keep history.

**Matching rules** decide whether records represent the same entity, using attributes such as name, email, property or supplier identifier, employee number, national identifier or location. Approaches:

- *Exact* – 100% match required
- *Fuzzy* – similarity-based
- *Probabilistic* – weighted confidence scoring

**Survivorship rules** decide which value wins when duplicates are merged:

- Most recent verified value wins
- Trusted source wins
- Highest quality (best-validated) value wins
- Manual review for unresolved conflicts

Matching and survivorship rules must be documented and approved per domain.

## Creation and update authority

For each domain, define who may create, update, approve and retire records, and who consumes them. Example – Employee: created and updated by HR; consumed by payroll, identity provider, analytics and ERP. **Consumers must never overwrite authoritative data.**

## Internal and external responsibilities

Internal teams own governance, quality, definitions, classification, retention and compliance – this cannot be outsourced.

Vendors **may** consume, integrate, validate and support processes. Vendors **may not** become owners, change governance rules, create competing sources of authority or bypass approved master data processes. Parallel master data repositories need explicit approval from architecture, data governance, information management and security. Temporary project databases must not quietly become unofficial Systems of Record.

## Sharing, reconciliation and quality

- **Sharing** happens through approved mechanisms – APIs, event streams/message brokers, data products, governed data platform sharing or pipelines – with classification, privacy, security and auditability considered. Minimise manual extracts.
- **Reconciliation** between authoritative and consuming systems runs at a frequency matched to criticality, detecting missing, invalid and duplicate records, sync failures, schema mismatches and quality drift.
- **Quality measures** are defined and monitored per domain:

| Dimension | Meaning |
|-----------|---------|
| Completeness | Required data is populated |
| Accuracy | Values are correct |
| Consistency | Values agree across systems |
| Timeliness | Data is current |
| Uniqueness | Duplicates are minimised |
| Validity | Business rules are satisfied |

- **Exception handling** covers duplicates, validation and integration failures, quality breaches, ownership conflicts and reconciliation failures, with escalation paths, resolution targets, accountability and audit trail.

## Governance tooling, classification and AI

- A data catalog / governance platform supports ownership visibility, business glossary, lineage, classification, sensitivity and retention labels – it enhances but does not replace authoritative systems.
- Each domain has a classification model (e.g. Open, Internal, Sensitive, Confidential, Restricted) and classification travels with the data.
- AI outputs – assistant responses, embeddings, vector stores, generated summaries or metadata, search indexes – are **not** master data and never authoritative.

## Review questions

1. Which master data domains does the solution touch, and what is the authoritative source for each?
2. Who is the named data owner and steward for each affected domain, and have they agreed to the design?
3. Does the solution create, update or retire master records? If so, is it authorised to, and how is the change propagated?
4. Could the solution overwrite authoritative values from a consuming system? What prevents it?
5. Does any vendor or project component create a local copy of master data that could become a parallel source of truth?
6. If records are merged from multiple sources, what matching and survivorship rules apply and where are they documented?
7. Which approved sharing mechanism is used, and are manual extracts avoided?
8. How and how often will the solution reconcile against the authoritative source, and who acts on discrepancies?
9. What quality measures (completeness, accuracy, uniqueness, etc.) will be monitored, and what are the thresholds?
10. What is the exception-handling and escalation path for duplicates, sync failures and ownership conflicts?
11. How is the classification of master data preserved in this solution, including any AI components?
