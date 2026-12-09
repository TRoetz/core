# Data and Information Standards

These pages are **example** data and information architecture standards. They describe how information is owned, governed, moved, reported and shared, and give the Architect agent concrete questions to ask when reviewing a solution. They are deliberately organisation-agnostic and vendor-neutral: adapt the roles, classification levels, review frequencies and example products to your own organisation before relying on them.

Key ideas across the set:

- Every business entity has one authoritative **System of Record** and a named business owner.
- **Classification, retention and ownership travel with information** wherever it is copied, transformed, reported or indexed – including into AI.
- Analytical platforms, reports, search indexes and AI outputs are **derived**, never authoritative.
- Lineage, metadata and a **data catalog** make information discoverable, traceable and auditable.
- External access is **named, least-privilege, time-bound and reviewed**.

## Pages

1. [Systems of Record](01-systems-of-record.md) – authoritative sources, governance roles and the SoR register.
2. [Master Data Ownership](02-master-data-ownership.md) – master data domains, golden records, matching, survivorship and reconciliation.
3. [Data Lineage](03-data-lineage.md) – mandatory lineage attributes, per-asset requirements and AI lineage.
4. [Data Governance](04-data-governance.md) – ownership, stewardship, quality, access, classification, retention and data products.
5. [Information Governance](05-information-governance.md) – governance of all information types, labels, records, collaboration sites and AI content.
6. [Reporting Governance](06-reporting-governance.md) – authoritative reporting sources, semantic models, KPI ownership, certification and AI insights.
7. [Data Platform Responsibilities](07-data-platform-responsibilities.md) – separation of concerns across catalog, data platform, engineering, BI and AI.
8. [Medallion Architecture](08-medallion-architecture.md) – Bronze, Silver and Gold layers and their rules.
9. [External Collaboration and Guest Access](09-external-collaboration-and-guest-access.md) – approved and prohibited patterns, guest lifecycle and registers.
10. [External Contractor Access to Collaboration Sites](10-external-contractor-access.md) – step-by-step procedure for read-only contractor access.
