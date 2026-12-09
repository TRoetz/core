# Data Lineage

Data lineage shows how information moves through the organisation – from creation, through transformation and integration, to reporting, analytics, AI, archive and disposal. It answers questions such as:

- Where did this information originate, and which system is authoritative?
- What transformations happened along the way?
- Which systems, reports and AI services consume it?
- What breaks if the schema changes or the source is retired?

Lineage underpins data and information governance, security, audit, analytics and AI. **Every business-critical data flow must be traceable.**

## Principles

- **End-to-end visibility** – significant datasets are traceable from origin to every known consumer: applications, data platforms, reports, APIs, integrations and AI.
- **Ownership and accountability** – each lineage path names the source owner, data owner, steward, technical custodian and consumer owner. Lineage is not just a technical artefact.
- **Metadata-driven** – lineage is harvested automatically from metadata (data catalog, data platform, pipeline tooling, databases, BI tool) rather than hand-drawn wherever possible.
- **Impact visibility** – before changing schemas, APIs, events, reports or data products, downstream impact must be understood.

## Mandatory lineage attributes

| Attribute | Examples |
|-----------|----------|
| Source | ERP, CRM, line-of-business system, GIS, database |
| Destination | Data platform, BI tool, API gateway, data product, AI index |
| Entity / schema | Customer, property, asset, employee, supplier |
| Transformation | Cleansing, mapping, enrichment, aggregation, derivation |
| ETL/ELT process | Pipeline, scheduled task, serverless function |
| Integration service | API, message broker, event bus, replication |
| Schedule / trigger | Real-time, event-driven, hourly, daily, weekly |
| Business owner / technical owner | Named accountability |
| Classification | Open, Internal, Sensitive, Confidential, Restricted |
| Retention | Applicable retention obligation |
| Quality controls | Validation rules applied |
| Schema version | Active version |
| Dependants | Known downstream consumers |
| AI consumption | Used by assistants, AI search, agents, RAG, machine learning? |

## Requirements by asset type

| Asset type | Must record | Target state |
|------------|-------------|--------------|
| Relational / NoSQL data | Tables, views, procedures, functions, data products, consumers | Catalog automatically harvests schemas, relationships, classifications, ownership |
| Files (CSV, spreadsheets, XML, JSON, PDF) | Source and destination location, owner, classification, retention | Business-critical files classified and catalogued |
| APIs | Endpoint, system owner, consumers, schema, classification | API gateway supplies lineage metadata |
| Events | Publisher, subscribers, event schema, security requirements | Every event has an owner and lifecycle |
| Reports | Data source, dataset, semantic model, publisher, consumers | Report-level lineage visible in the catalog |
| Semantic models | Measures, calculations, source tables, data products | Semantic models are governed business assets |
| Data products | Source system, steward, quality rules, consumers | Data products are reusable enterprise assets |

## AI lineage

Lineage traditionally stops at reports; it must now extend into AI. The organisation must be able to explain what sources an AI answer drew on, which systems contributed, and who owns them.

- **Knowledge sources** (document libraries, collaboration spaces, wikis, data platform tables, data products) record owner, classification, retention, review date and relationship to the System of Record.
- **Embeddings and vector indexes** are derived assets, never Systems of Record. Record source documents, source systems, embedding model and refresh schedule.
- **Grounding datasets** for RAG record the authoritative source, owner, classification, refresh frequency and consumers. Target: every AI answer traceable to an authoritative source.
- **AI agents** record prompt sources, tool usage, API invocations, data sources and decision points, so AI-driven actions are fully auditable.

## The data catalog as lineage platform

A data catalog / governance platform (e.g. Microsoft Purview, Collibra, Alation, DataHub) should be the authoritative catalogue of data sources, Systems of Record, master data domains, glossary, lineage, classification, ownership and AI metadata. It answers: what exists, how it moves, how sensitive it is, who is accountable, where it can be found, and how it is controlled.

## Classification inheritance

Classification travels along the lineage path. For example:

```text
Source system → Integration layer → Data platform → BI report → AI assistant
```

Restricted data stays Restricted at every hop. Lineage is how inheritance is verified.

## Reference target-state flow

```text
System of Record
      │
      ▼
Integration layer (API gateway / functions / message broker)
      │
      ▼
Data platform (Bronze → Silver → Gold)
      │
      ▼
Semantic models
      │
      ▼
Reports and dashboards
      │
      ▼
AI knowledge layer (assistants / AI search / RAG)
```

At every step the organisation should know origin, owner, who changed it, who consumes it, classification, downstream impacts and AI usage.

## Review questions

1. What are the sources, destinations and intermediate hops of every data flow this solution introduces or changes?
2. Is each lineage path recorded with business owner, technical owner, classification, retention and schedule?
3. Can lineage be harvested automatically by the data catalog, or will it rely on manual documentation – and who maintains it?
4. What transformations are applied, and where is the transformation logic version-controlled and documented?
5. Which downstream reports, data products, APIs or AI services depend on the data, and how will they be notified of schema changes?
6. How is schema versioning handled for APIs, events and tables the solution publishes?
7. Does classification carry through every hop, including into reports and AI indexes?
8. If AI is involved, can an answer or agent action be traced back to its authoritative sources, tools and API calls?
9. For embeddings or vector stores, what are the source documents, embedding model and refresh schedule?
10. What is the impact on lineage and consumers if a source system in this flow is retired or replaced?
