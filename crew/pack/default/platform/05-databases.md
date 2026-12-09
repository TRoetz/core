# Databases

Databases underpin digital services, integrations, analytics, reporting, AI and operational systems. Database technology must be chosen deliberately from business requirements — not from familiarity, history or vendor preference — to limit sprawl, improve supportability and security, strengthen governance and disaster recovery, and keep data ready for analytics and AI.

Every database must have business, technical and support ownership, recovery requirements, a classification, retention requirements, lineage participation and lifecycle management.

## Selection principles

- **Simplest suitable platform** — complexity adds cost, skills demand, security risk and operational overhead.
- **System-of-record alignment** — databases backing systems of record need stronger governance than analytical or transient stores.
- **Data ownership before technology** — business domains own information; the database only stores and processes it.
- **Cloud appropriate** — prefer managed cloud services where they meet requirements.
- **Portability** — avoid unnecessary lock-in.
- **AI ready** — support analytics, data products, enterprise search and AI agents.

## Relational platforms

Relational databases remain the default for transactional systems needing ACID consistency, structured data, strong relationships and auditable transactions.

| Platform | Typical use | Strengths | Constraints | Direction |
|----------|-------------|-----------|-------------|-----------|
| Self-managed commercial RDBMS (e.g. SQL Server, Oracle on VMs/on-premises) | Existing systems of record, line-of-business apps, workloads relying on stored procedures, CDC, agent jobs | Mature, strong tooling, broad vendor support, existing skills | Infrastructure overhead, licensing, HA complexity, on-premises dependency | Retain for existing operational workloads; not the automatic choice for new cloud-native solutions |
| Managed relational PaaS (e.g. Azure SQL Database, Amazon RDS/Aurora, Cloud SQL) | New cloud applications, APIs, integration services, modern business apps | Managed backup, patching and HA; integrated security; low ops overhead | Less suited to heavy instance-level customisation or agent-job dependencies | **Preferred** for new cloud-native relational workloads |
| Managed instance / high-compatibility PaaS (e.g. Azure SQL Managed Instance, RDS Custom) | Modernising legacy engines, vendor ERP migrations, lift-and-shift | High compatibility with less platform management | Higher cost; can carry technical debt forward if ungoverned | Migration pathway, not the default long-term destination |
| PostgreSQL (managed or self-hosted) | Modern and cloud-native apps, open-source platforms, GIS/spatial, microservices, integration | Open standards, low licensing cost, broad cloud support, portability | Requires PostgreSQL skills and a support model | **Strategic** open option where vendors do not mandate another engine |

## NoSQL platforms

Use NoSQL for flexible schemas, very large scale, high transaction volume or event-driven designs — not merely to avoid relational modelling. Relational systems should generally stay relational.

- **Preferred managed NoSQL** (e.g. Azure Cosmos DB, Amazon DynamoDB, Firestore/Bigtable) for event-sourced systems, high-velocity APIs, distributed applications, AI metadata, session state, catalogues and metadata repositories. Must support ownership, classification, backup, monitoring and lineage.
- **Other NoSQL / specialist stores** (e.g. MongoDB, Cassandra, Redis, Neo4j and other graph databases, dedicated vector databases) require architecture approval with business justification, support model, and security, cost and governance assessments.

## Selection criteria

| Dimension | Questions to answer |
|-----------|---------------------|
| Data ownership | Who owns the data? Is it a system of record? What governance applies? |
| Transactions | Are ACID transactions required, or is eventual consistency acceptable? |
| Availability | What uptime is required? RTO and RPO must be defined **before** selection. |
| Recovery | What are the backup, restore and DR approaches? Recovery must be tested — backups alone are not enough. |
| Support capability | Do we have skills and a support model beyond the project? Is there dependence on niche partner skills? |
| Security | Encryption at rest and in transit, role-based access, auditing, logging, monitoring. |
| Governance | Can it be catalogued, classified and included in lineage in the data governance tool (e.g. Microsoft Purview, AWS Glue/DataZone, Google Dataplex, OpenMetadata)? |
| Cost | Licensing, infrastructure, support, backup and growth across the full lifecycle. |
| Data residency | Where is data stored? Are residency and regulatory obligations met (especially for AI, SaaS and cloud)? |
| Portability | Could we migrate away? How proprietary is it? |
| Analytics and AI | Can metadata and lineage be exposed and the data consumed by the data platform? |

Target flow for analytics and AI consumption:

```text
Database → Integration layer → Data platform → Data products → Reporting → AI
```

## Governance requirements

Every database has:

- **Business owner** — accountable for the information.
- **Technical owner** — accountable for platform operation.
- **Support owner** — accountable for support.
- **Data classification** — e.g. Open, Internal, Sensitive, Confidential, Restricted.
- **Retention requirements** — aligned with information governance.
- **Catalogue registration** — discoverable and classified.
- **Lineage participation** — visible in enterprise lineage.

## AI and databases

AI must not consume unmanaged databases directly.

```text
Approved:   Database → Governed data product → Search / retrieval → AI
Prohibited: Production database → AI model   (without governance, lineage, classification and security controls)
```

## Target state

| Platform | Position |
|----------|----------|
| Self-managed commercial RDBMS | Existing operational systems |
| Managed relational PaaS | Default for new cloud-native transactional apps |
| Managed instance PaaS | Migration pathway for legacy modernisation |
| PostgreSQL | Preferred open-standards platform |
| Managed NoSQL | Scalable, event-driven and AI-supporting workloads |

All platforms participate in cataloguing, lineage, classification, data products and AI governance. The goal is not standardisation for its own sake but a governed, supportable, future-ready data estate.

## Review questions

1. Which database platform has been chosen, and why is it the simplest one that meets the requirements?
2. Is this database a system of record? Who are its business, technical and support owners?
3. What are the RTO and RPO, and how do the chosen backup, replication and DR options meet them?
4. When will restore and failover be tested, and by whom?
5. What is the data classification, and how are encryption, access control and auditing configured to match it?
6. Are there data residency obligations, and does the chosen region and service satisfy them?
7. If a NoSQL or specialist store is proposed, why is relational unsuitable, and has the approval with support and cost assessment been obtained?
8. Does the organisation have the skills and support model to run this platform after the project ends?
9. What is the full lifecycle cost (licensing, compute, storage, backup, growth)?
10. How will the database be registered in the data catalogue and included in lineage, and what retention rules apply?
11. If AI or analytics will use this data, is it exposed via a governed data product rather than direct access?
