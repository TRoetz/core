# Reporting Governance

Reporting governance sets the standards, ownership, controls and lifecycle for reports, dashboards, KPIs, semantic models, analytics products and AI-generated insights, so that they are trusted, transparent and traceable to authoritative sources.

Without it, organisations see different reports giving different answers, uncontrolled spreadsheet reporting, conflicting KPI calculations, duplicate datasets, untrusted dashboards, inconsistent executive reporting and AI-generated misinformation. The aim is that **every report, KPI, measure and AI insight can be traced back to an approved authoritative source.**

## Principles

- **Report once, consume many** – build reusable governed reporting assets (semantic models, data products) used by executive, operational, self-service and AI consumers instead of duplicating logic.
- **Authoritative data first** – reports are built from Systems of Record, governed data products or certified semantic models – never from unmanaged spreadsheets, local datasets, stale extracts or duplicate repositories. The source is always visible.
- **Business ownership** – the business owns definitions, KPIs, business rules, interpretation and approval of official reporting; technology provides platforms and delivery.
- **Transparency** – users can see sources, owners, calculation methods, refresh schedules and known quality limitations. No black boxes.
- **Governed AI** – AI summaries, recommendations and insights are explainable, traceable and never authoritative.

Scope: reports, dashboards, scorecards, KPIs, operational/strategic/executive reporting, data products, semantic models and AI-generated insights.

## Authoritative reporting sources

| Source type | Examples |
|-------------|----------|
| Systems of Record | ERP, CRM, asset management, regulatory, GIS, HR |
| Approved data products | Customer, property, asset, supplier data products |
| Certified semantic models | Finance, customer, asset models |

Every report records its source systems, data product, semantic model, business owner and technical owner in a reporting source register.

## Operational vs enterprise reporting

| | Operational reporting | Enterprise reporting |
|---|---|---|
| Purpose | Day-to-day operations (request volumes, revenue collection, maintenance, service performance) | Strategic decisions (executive dashboards, organisational performance, strategic KPIs) |
| Owner responsibilities | Accuracy, business validation, performance monitoring, user support, currency | Executive reporting standards, KPI governance, cross-domain consistency |
| Requirements | Near real-time where needed, authoritative data, regular review, documented owner | Certified semantic models, approved KPI definitions, traceability, enterprise standards |

## Access

Least privilege, based on business need, role and classification. Requests include justification, owner approval and classification assessment. Reviews are **quarterly for sensitive reporting** and **annually for general reporting**. AI must never surface information the user is not authorised to see; security trimming is enforced in the BI tool, data platform, AI assistants and AI search.

## Semantic models and measures

Semantic models hold shared KPIs, measures, dimensions and logic and are strategic assets. Each defines owner, steward, authoritative source, refresh schedule, classification and supported reports. Target state: move calculations out of individual reports into governed semantic models.

Every measure or KPI (e.g. revenue, arrears, customer satisfaction, asset availability, SLA compliance) has a business owner, business definition, calculation rules, data sources and refresh frequency. **No KPI exists without ownership, documentation and approved logic.** Definitions are kept in the business glossary of the data catalog.

## Certification

Reports are not authoritative by default.

| Level | Meaning |
|-------|---------|
| Draft | Work in progress; not for decision making |
| Team approved | Validated for departmental use |
| Enterprise certified | Approved for organisational, executive and governance reporting |

Certification requires approved sources, defined ownership, data quality validation, complete metadata and security compliance.

## Freshness and quality

Every report shows last refresh time, refresh frequency and currency status. Typical categories: real-time (event-driven), near real-time (minutes), hourly, daily (most enterprise reporting), monthly (financial/governance). Freshness expectations are documented and communicated.

Each reporting asset identifies its quality controls, validation processes and known limitations (completeness, accuracy, timeliness, consistency, uniqueness), and limitations are visible to consumers.

## Classification

Reports inherit the classification of their underlying data – e.g. public dashboards (Open), operational reporting (Internal), departmental (Sensitive), executive (Confidential), security or investigative (Restricted).

## Lifecycle and retirement

Reports are retired when unused, replaced, their source systems are retired, or the business need ends. Retirement involves stakeholder notification, dependency analysis (lineage, BI impact analysis, catalog metadata), archival and decommissioning approval.

## AI-generated narrative and insight

AI may produce summaries, briefings, trend analysis and narratives. These are **derived information**. Each AI output identifies its source data, data owner, model used, generation date and limitations; users can see what data was used and how. AI-generated operational or executive content is **human-reviewed before publication**.

AI must not modify source data, become an authoritative source, override approved KPIs, invent unsupported conclusions or bypass governance.

## Target-state flow

```text
System of Record → Integration layer → Data platform → Data products
  → Certified semantic models → BI reports → AI narrative & insights
```

At each layer: owner, origin, transformation, consumers, classification and AI involvement are known.

## Review questions

1. What reports, dashboards or KPIs does the solution deliver, and which authoritative source, data product or semantic model does each use?
2. Are any reports built on spreadsheets, local extracts or unmanaged datasets? What is the plan to replace them?
3. Who is the business owner for each report and KPI, and where are KPI definitions and calculation rules documented?
4. Will calculations live in a governed semantic model rather than inside individual reports?
5. What certification level is each report targeting, and what evidence will support certification?
6. What freshness does the business need, and is it displayed to users along with last refresh time?
7. How are row/object-level security and access reviews implemented, and do AI features respect the same controls?
8. What classification does each report inherit, and does distribution (export, subscriptions, embedding) respect it?
9. If AI generates narratives or insights, do they cite sources, model and date, and who reviews them before publication?
10. Which existing reports does this replace, and what is the retirement and dependency-analysis plan?
11. How are known data quality limitations surfaced to report consumers?
