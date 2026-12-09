# Medallion Architecture

The medallion architecture organises analytical data in the data platform or lakehouse into three progressively refined layers – **Bronze, Silver and Gold**. Each layer has a clear purpose, quality expectation and set of permitted consumers, which makes data trustworthy, traceable and reusable for reporting, data products and AI.

It sits between the integration layer and semantic models in the reference flow:

```text
Systems of Record → Integration layer → Bronze → Silver → Gold → Semantic models / data products → BI / AI
```

The pattern is platform-neutral and can be implemented on any lakehouse or warehouse (e.g. Microsoft Fabric, Databricks, Snowflake, BigQuery) using schemas, catalogs, databases or storage zones per layer.

## Layers

| | Bronze (raw) | Silver (validated) | Gold (business-ready) |
|---|---|---|---|
| Purpose | Land source data as received | Clean, conform and validate | Serve curated, consumable datasets |
| Shape | Source-aligned; mirrors source schema | Conformed entities, standard types, keys and codes | Business-aligned models, aggregates, data products |
| Transformation | Minimal – add ingestion metadata only | Cleansing, deduplication, standardisation, business rules, master data alignment | Aggregation, KPIs, dimensional/star models, enrichment |
| Quality | As per source; no guarantees | Validated against defined rules; failures quarantined | Certified to agreed quality thresholds |
| History | Retain raw history / append-only for replay and audit | Track change (e.g. SCD) where needed | As required by consumers |
| Consumers | Data engineers only | Engineers, analysts, data scientists (approved) | BI, semantic models, data products, sharing, AI grounding |
| Ownership | Platform/engineering team as custodian | Domain data steward with engineering | Data product owner / domain owner |

## Principles

- **Layers are one-directional.** Data moves Bronze → Silver → Gold; downstream layers never write back upstream, and nothing writes back to the System of Record from the lakehouse except via approved integration.
- **Bronze is immutable and replayable.** Keep raw data so Silver and Gold can be rebuilt; record source system, extract time, batch/run ID and schema version.
- **Business rules live in Silver and Gold**, in version-controlled, tested transformation code – not in reports.
- **Gold is the consumption contract.** Reports, semantic models, external shares and AI grounding read from Gold (or approved data products built on it), not from Bronze or Silver.
- **The medallion layers are not a System of Record.** Authority stays with source systems; the lakehouse is a governed derived copy.
- **Classification travels through every layer.** Sensitive fields are classified at Bronze; masking, tokenisation or exclusion is applied in Silver/Gold according to consumer need. Access to Bronze is the most restricted because it is uncleansed and may contain all source attributes.
- **Retention applies per layer.** Raw data retention must still comply with applicable privacy and records legislation; deletion requests and disposal must propagate through all layers.
- **Lineage is captured automatically** from pipeline and transformation tooling into the data catalog across all three layers.

## Operational requirements

| Area | Requirement |
|------|-------------|
| Pipelines | Each has owner, schedule/trigger, dependencies, retry policy, monitoring/alerting and classification |
| Data quality | Checks at Bronze→Silver (schema, completeness, validity) and Silver→Gold (business rules, reconciliation to source); failed records quarantined, not silently dropped |
| Schema change | Source schema changes detected at Bronze and handled by versioning; downstream impact assessed via lineage |
| Naming | Consistent conventions identifying layer, domain and entity |
| Environments | DEV → TEST → PROD with pipelines and transformations promoted through CI/CD |
| Cost and performance | Incremental loads, partitioning and compaction appropriate to volume |
| Observability | Freshness, row counts, quality results and failures visible to owners |

## AI considerations

Grounding datasets, feature stores and vector indexes are built from Gold (or certified data products), carry their classification and lineage, and are refreshed on a defined schedule. AI must never ground on Bronze data.

## Review questions

1. Which source systems land in Bronze, by what mechanism, and what ingestion metadata (source, timestamp, run ID, schema version) is captured?
2. Is Bronze retained immutably to allow replay, and how long is raw data retained under applicable privacy and records legislation?
3. Where exactly are cleansing, deduplication and business rules applied, and is that logic version-controlled and tested?
4. What data quality checks run between layers, and how are failing records quarantined, reported and remediated?
5. Which Gold datasets or data products will consumers (BI, shares, AI) use, and is direct access to Bronze/Silver prevented?
6. How is sensitive data classified, masked or excluded as it moves through the layers, and who can access each layer?
7. How are source schema changes detected and their downstream impact assessed?
8. How do deletion or correction requests in the System of Record propagate through all three layers and any AI indexes?
9. Is lineage across Bronze, Silver and Gold captured automatically in the data catalog?
10. How are pipelines promoted across environments and monitored for freshness and failure?
11. Is there any path by which lakehouse data is written back to operational systems, and if so, is it via an approved integration?
