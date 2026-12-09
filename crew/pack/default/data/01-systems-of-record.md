# Systems of Record

A System of Record (SoR) is the authoritative source of truth for a business domain, entity or class of information. It is the place where the master version of that information is created, maintained and governed. Other systems, integrations, reports, analytics and AI solutions consume from it.

Without clearly identified Systems of Record, organisations suffer duplicated and conflicting data, inconsistent reporting, complex integrations, poorly grounded AI, higher support costs and weak accountability.

**Every authoritative business entity the organisation manages must have an identified System of Record.**

Being a System of Record does not mean all copies of the data live in one platform. It means one platform is formally recognised as the authoritative location for the master version.

## Core principles

| Principle | What it means |
|-----------|---------------|
| Single authoritative source | Each business entity (customer, property, asset, employee, supplier, financial transaction, …) has exactly one master source. Competing sources of authority are not permitted. |
| Business ownership | Each SoR has a named business owner accountable for quality, definitions, security, lifecycle, regulatory obligations and sharing approvals. Ownership cannot be delegated to a vendor or a product. |
| Stewardship | Data stewards keep information accurate, complete and fit for use: quality monitoring, issue resolution, metadata, classification and business rules. |
| Technology independence | An SoR is a business accountability concept. Platforms change; domain ownership does not. |
| Consumer awareness | Consumers know where authoritative data originates, whether it is read-only, whether updates are allowed, and what latency and synchronisation frequency apply. |

## Governance roles per domain

| Role | Accountable / responsible for |
|------|-------------------------------|
| Business owner | Business outcomes, regulatory requirements, quality expectations, sharing approvals |
| Data owner | Data governance, definitions, lifecycle, data controls |
| Data steward | Quality monitoring, metadata maintenance, quality issue management |
| Technical custodian | Platform management, security controls, backup and recovery, administration, support |
| Architecture owner | Architecture alignment, integration patterns, technology compliance, lineage visibility |

## Typical enterprise data domains

Each of these usually needs an authoritative SoR identified (adapt to your organisation):

- **Customer** – profiles, contact details, communication preferences, relationships
- **Property / location** – addresses, parcels, legal descriptions, sites
- **Asset** – physical and digital assets (infrastructure, buildings, fleet, technology)
- **Finance** – general ledger, payables, receivables, budgets
- **Employee** – people, organisation structure, positions
- **Regulatory** – permits, licences, consents, compliance activities
- **Spatial** – GIS layers and spatial references
- **Supplier** and **Contract** – vendors, agreements, statements of work
- **Service request** – customer interactions and requests
- Industry- or service-specific domains as required

## System of Record register

Maintain a register entry for every SoR containing:

| Field | Content |
|-------|---------|
| Authoritative system | The application designated as master |
| Business owner, data owner, data steward, technical custodian | Named people or roles |
| Authoritative entities | Entities the system owns (e.g. Customer, Asset) |
| Downstream consumers | Reporting, integration, portals, AI systems, data products |
| Integration methods | Approved sharing methods (APIs, events, pipelines, data products, secure file transfer) |
| Data quality rules | Mandatory attributes, format validation, deduplication, referential integrity |
| Retention requirements | Driven by legislation, records obligations, operational need and policy |
| Current limitations | Incomplete or duplicate data, legacy constraints, integration gaps |
| Target-state direction | Replacement, consolidation or master data alignment planned |

## Relationships to other standards

- **Data lineage** – every SoR participates in lineage showing origin, movement, transformation and consumption (including reporting and AI usage), ideally captured in governance tooling.
- **Information governance** – classification, security, retention, privacy, records management, metadata and auditability obligations travel with the information wherever it is replicated.
- **Data catalog / governance platform** – a governance platform (e.g. Microsoft Purview, Collibra, Alation, Atlan) describes, classifies and traces information assets. It does **not** replace Systems of Record.

## Classification

All information in an SoR is classified using the organisation's classification scheme. An example five-level scheme:

| Level | Examples |
|-------|----------|
| Open | Published reports, open data, website content |
| Internal | General, non-sensitive business information |
| Sensitive | Commercial or business-sensitive information |
| Confidential | Employment records, procurement evaluations, financially sensitive data |
| Restricted | Security, identity, legally privileged, critical infrastructure information |

## Minimum metadata

Each SoR should expose: information owner, data domain, classification, created and modified dates, source system, record type, retention category, business function and privacy indicators. Metadata underpins discovery, compliance, search, analytics and AI grounding.

## Systems of Record and AI

AI solutions must consume from authoritative sources and must **not** become authoritative sources themselves. The following are derived views, not Systems of Record:

- Vector databases, embedding stores, AI and search indexes
- Generated reports, summaries and chat histories
- AI agents

Any exception requires explicit approval from architecture, data governance, information management and security.

## Target state

- Every domain has a known SoR, and every SoR has an owner.
- Every information asset is classified.
- Every data flow and integration is discoverable and documented.
- Every report traces back to authoritative sources.
- Every AI solution is grounded in governed information.
- Vendors understand which sources are authoritative.

## Review questions

1. Which business entities does this solution create, update or consume, and what is the System of Record for each?
2. Is the solution proposing to become a System of Record? If so, is it registered with a named business owner, data owner, steward and technical custodian?
3. Does any part of the design create a second, competing source of authority for an existing entity?
4. Is consumed data read-only in this solution, and if updates are needed, how are they written back to the SoR rather than kept locally?
5. What latency and synchronisation frequency does the solution assume, and does the SoR support it?
6. Which approved integration method (API, event, pipeline, data product) is used to obtain authoritative data?
7. What classification applies to the data, and how is it preserved in every copy the solution creates?
8. Does the solution expose the minimum metadata (owner, domain, classification, retention category, privacy indicators)?
9. If AI, search indexes or vector stores are involved, how is it made clear they are derived and refreshed from the SoR?
10. Will the SoR register need updating (new consumers, integration methods, limitations or target-state changes) as part of delivery?
