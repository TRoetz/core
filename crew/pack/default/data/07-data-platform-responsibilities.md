# Data Platform Responsibilities

The data platform is not one product. It is a set of platforms, services, governance capabilities and operational processes that together provide storage, integration, processing, transformation, data products, reporting, analytics, AI, metadata management and knowledge discovery.

Each capability has a defined responsibility and should not needlessly overlap another. The goal is a clear separation of concerns inside a fully governed end-to-end ecosystem.

## Capability model

| Capability | Primary role | Example products |
|------------|--------------|------------------|
| Data catalog / governance | Metadata, classification, lineage, ownership | Microsoft Purview, Collibra, Alation, DataHub |
| Enterprise data platform | Central analytical storage, data products, governed sharing | Snowflake, Databricks, Google BigQuery, Amazon Redshift |
| Data engineering & analytics | Ingestion, pipelines, lakehouse, semantic modelling, data science | Microsoft Fabric, Databricks, dbt + orchestrator, AWS Glue |
| BI tool | Visualisation, dashboards, self-service | Power BI, Tableau, Looker, Qlik |
| AI / knowledge layer | Assistants, AI search, RAG, agents | Copilot-style assistants, enterprise AI search, custom RAG |

Some organisations combine roles in one product; the responsibilities still apply.

## Reference flow

```text
Systems of Record
      │
      ▼
Integration layer (API gateway, message broker, event bus, functions)
      │
      ▼
Enterprise data platform
      │
      ▼
Data engineering & analytics (Bronze → Silver → Gold)
      │
      ▼
Semantic models
      │
      ▼
BI tool
      │
      ▼
AI / enterprise search
```

The data catalog governs metadata, classification, lineage and ownership across the whole flow.

## Enterprise data platform

The trusted central repository for analytical workloads. It consumes, consolidates, enriches and governs information for downstream use – it does **not** replace operational Systems of Record.

| Role | Responsibilities |
|------|------------------|
| Storage | Structured, semi-structured, historical and analytical data; historical retention; scalable compute; secure access |
| Data products | Primary home for governed data products (customer, property, asset, financial). Each has product owner, data owner, steward, classification, quality rules, consumers and lifecycle |
| Sharing | Internal (business units → data products → analytics consumers) and external to approved partners, vendors and agencies. Each share defines owner, purpose, classification, retention and access controls |
| Transformation | ELT, aggregation, cleansing, enrichment, standardisation – documented, governed, lineage-enabled and auditable |
| Analytics | Enterprise reporting, BI, advanced analytics, data science, ML. Operational workloads stay in operational platforms |
| Access | Through data products, secure views, semantic models, APIs or platform shares. Avoid shared credentials, uncontrolled exports and manual extracts |
| Governance | Expose metadata for lineage, ownership, classification, quality and consumption; harvested into the catalog; identify AI consumers and data products used by AI |

**Not for:** transactional applications, business workflow, or replacing ERP, CRM or asset systems.

## Data engineering and analytics

Complements the data platform; does not replace governance.

- **Engineering** – preparation, ingestion, transformation, orchestration and data quality processing using pipelines, dataflows and lakehouse workloads.
- **Pipelines** – preferred processing mechanism. Each pipeline defines owner, schedule, dependencies, retry policy, monitoring and classification.
- **Lakehouse** – organised as Bronze (raw, source-aligned), Silver (validated, standardised, business rules applied) and Gold (business-, reporting- and AI-ready). See *Medallion Architecture*.
- **Semantic models** – KPI, measure and business logic management for consistent reporting; each with owner, steward, classification and refresh policy; the natural provider to the BI tool.
- **AI and data science** – ML, predictive and AI analytics that maintain classification, lineage, ownership and auditability.

**Not approved:** becoming a shadow System of Record.

## BI tool

Responsible for dashboards, reports, KPI visualisation and self-service analytics – **not** enterprise storage, master data or Systems of Record.

- **Workspaces** have owner, business purpose, classification and lifecycle. Types: *Personal* (pilot/individual, never authoritative), *Team* (departmental), *Enterprise* (certified).
- **Datasets / semantic models** have a business owner (meaning), technical owner (operation) and steward (governance), and define sources, classification, refresh policy and consumers.
- **Certification** – Draft → Team approved → Enterprise certified; requires approved sources, ownership, quality and approved definitions.
- **Access** – aligned to classification, need and least privilege, with row-level, object-level security and security trimming. AI consumers must not bypass these controls.
- **Deployment pipelines** – DEV → TEST → PROD for controlled, traceable releases.
- **Self-service** – personal analysis, team reporting and ad-hoc exploration are encouraged; unofficial enterprise KPIs, duplicate semantic models and unmanaged executive reporting are not. Self-service builds on certified semantic models.
- **AI features** (narratives, natural-language Q&A, assistants) reference approved datasets and models, are explainable and traceable, and show source, freshness, owner and AI involvement. They must not override approved KPIs, introduce unsupported conclusions or become Systems of Record.

## Target state

The data platform stores and governs analytical information; engineering tooling transforms and prepares it; semantic models standardise logic; the BI tool consumes governed models; the catalog governs metadata, classification and lineage; AI consumes governed information through approved pathways. Every report traces to an authoritative source, every AI insight is explainable, every dataset is owned and every platform has a clear responsibility.

## Review questions

1. Which platform capability does each component of the solution use, and does any component take on a responsibility assigned elsewhere (e.g. BI tool as storage, data platform as workflow engine)?
2. Is any analytical store at risk of becoming a shadow System of Record or being written back to by operational processes?
3. How do consumers access data – through data products, secure views, semantic models, APIs or shares – and are shared credentials and manual extracts excluded?
4. Does every pipeline define owner, schedule, dependencies, retry policy, monitoring and classification?
5. Are transformations version-controlled, documented and lineage-enabled so the catalog can harvest them?
6. If a data product is created, who is its product owner and steward, what are its quality rules, and how is its lifecycle managed?
7. For any external data share, what are the owner, purpose, classification, retention and access controls?
8. Which BI workspace type is used, and is the path DEV → TEST → PROD in place for reports and models?
9. How are row-level and object-level security implemented, and are AI/natural-language features subject to the same controls?
10. Which AI consumers use data from the platform, and are they registered so lineage and classification can be tracked?
11. Does self-service usage stay within boundaries, or does the design risk duplicate semantic models or unofficial KPIs?
