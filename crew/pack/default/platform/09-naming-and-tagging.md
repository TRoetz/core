# Naming and Tagging

Naming and tagging standards give every technology asset a consistent, governed identity so it can be located, managed, supported, secured and costed. Without them organisations suffer operational confusion, higher support effort, duplication, poor cost visibility, governance and security gaps, inaccurate reporting, AI asset sprawl and difficult impact analysis.

Every asset should be understandable from its name and tags: purpose, ownership, environment, location, classification, cost allocation and technology category. These standards apply across the landing zone, hybrid platforms, data and reporting platforms, integration, AI, data governance, DevSecOps, monitoring and security operations.

Adapt the prefix `org`, resource-type abbreviations and region codes below to your organisation and cloud provider. Where a provider publishes recommended abbreviations (e.g. the Azure Cloud Adoption Framework abbreviations), prefer them.

## Naming principles

- **Human readable** — understandable by support, architects, security, partners and business stakeholders.
- **Consistent** — the same convention in every environment.
- **Predictable** — purpose can be inferred from the name alone.
- **Environment aware** — environment is always visible.
- **Automation friendly** — works with IaC (e.g. Terraform, Bicep, CloudFormation, Pulumi) and policy engines; respects provider length and character limits.
- **Vendor neutral** — survives technology replacement.

## Standard pattern

```text
<type>-<service>-<environment>-<region>
```

Examples: `app-orders-prd-euw`, `sql-customer-prd-euw`.

### Environment codes

| Environment | Code |
|-------------|------|
| Development | dev |
| Test | tst |
| UAT | uat |
| Production | prd |
| Sandbox | sbx |
| Proof of concept | poc |

### Region codes (examples — define one table per provider)

| Region | Code |
|--------|------|
| Primary region (e.g. West Europe / eu-west-1 / europe-west1) | euw |
| Secondary region (e.g. North Europe / eu-central-1 / europe-west4) | eun |
| US East (e.g. East US / us-east-1 / us-east1) | use |
| Asia Pacific (e.g. Southeast Asia / ap-southeast-1) | apse |

## Conventions by resource category

| Category | Pattern | Example |
|----------|---------|---------|
| Governance hierarchy node | `mg-<purpose>` | `mg-platform`, `mg-landingzones`, `mg-connectivity`, `mg-security`, `mg-sandbox`, `mg-decommissioned` |
| Account / subscription | `sub-<service>-<env>-<region>` (or `org-<service>-<env>`) | `sub-integration-dev-euw`, `sub-data-prd-euw`, `sub-ai-prd-euw`, `sub-partner-acme-prd-euw` |
| Resource group / stack | `rg-<service>-<env>-<region>` | `rg-orders-prd-euw`, `rg-ai-search-prd-euw` |
| Application | `app-<service>-<env>-<region>` | `app-payments-prd-euw` |
| Function | `func-<service>-<env>-<region>` | `func-customer-sync-prd-euw` |
| API (gateway) | `api-<service>-<version>` | `api-customer-v1` |
| Message broker / bus | `sb-<service>-<env>` | `sb-integration-prd` |
| Event routing | `eg-<service>-<env>` | `eg-orders-prd` |
| Workflow | `logic-<service>-<env>` | `logic-invoices-prd` |
| Relational database | `sql-<service>-<env>` | `sql-customer-prd` |
| PostgreSQL | `pg-<service>-<env>` | `pg-gis-prd` |
| NoSQL | `nosql-<service>-<env>` (or provider abbreviation, e.g. `cosmos-`, `ddb-`) | `nosql-catalogue-prd` |
| Storage account / bucket | `st<org><service><env><region>` (no hyphens where disallowed; globally unique) | `storgordersprdeuw` |
| Hosted LLM service | `llm-<service>-<env>` (e.g. `aoai-`, `bedrock-`, `vertex-`) | `llm-customerassist-prd` |
| Search service | `srch-<service>-<env>` | `srch-knowledge-prd` |
| AI agent | `agent-<businessfunction>-<env>` | `agent-support-prd` |
| AI model | `model-<purpose>-<version>` | `model-productadvisor-v1` |
| Model deployment | `deploy-<model>-<env>` | `deploy-chatmodel-prd` |
| Search index | `idx-<domain>-<env>` | `idx-customers-prd` |
| Vector store | `vec-<domain>-<env>` | `vec-documents-prd` |

Rules:

- Hierarchy names reflect governance functions, stay stable and avoid project names.
- Account names identify service, environment and geography.
- A resource group serves a single operational purpose — do not mix unrelated workloads.
- Application names align to the business service, architecture documentation and CMDB records.
- Model deployments record owner, environment, purpose and classification.
- Search indexes record data owner, source system and classification.
- Vector stores are **derived assets, not systems of record**, and must keep lineage to their sources.

## Tagging standards

Tags (labels) carry governance metadata and are **mandatory**. Use consistent key casing across providers (some, e.g. GCP labels, require lowercase keys).

| Group | Keys | Example values |
|-------|------|----------------|
| Ownership | `BusinessOwner`, `TechnicalOwner`, `SupportOwner`, `CostOwner` | `BusinessOwner=jane.doe@org.example`, `TechnicalOwner=platform-engineering`, `CostOwner=digital-services`, `SupportOwner=service-desk-l2` |
| Cost | `CostCentre`, `BusinessUnit`, `Programme`, `Project`, `Service` | `CostCentre=CC1234`, `BusinessUnit=Operations`, `Programme=ERP`, `Project=ERP-Replacement`, `Service=IntegrationPlatform` |
| Environment | `Environment`, `Lifecycle` | `Environment=PROD`, `Lifecycle=Operational` |
| Classification | `Classification` | `Open`, `Internal`, `Sensitive`, `Confidential`, `Restricted` (align to the organisation's data classification taxonomy) |
| AI governance | `AIEnabled`, `AIOwner`, `AIModel`, `AIPurpose`, `AIRiskClassification` | `AIEnabled=True`, `AIModel=<model-family>`, `AIOwner=digital-services`, `AIPurpose=KnowledgeDiscovery`, `AIRiskClassification=Medium` |
| Data governance | `DataOwner`, `DataSteward`, `SystemOfRecord`, `CatalogueRegistered` | `DataOwner=Finance`, `DataSteward=data-office`, `SystemOfRecord=True`, `CatalogueRegistered=True` |
| Lifecycle | `CreatedDate`, `ReviewDate`, `ExpiryDate`, `LifecycleStatus` | `CreatedDate=2026-08-31`, `ReviewDate=2027-08-31`, `LifecycleStatus=Operational` |
| Partner | `Vendor`, `ContractReference`, `ExpiryDate`, `Sponsor` | `Vendor=ExamplePartner`, `ContractReference=SOW-2026-001`, `Sponsor=digital-services`, `ExpiryDate=2027-06-30` |

Prefer role or team identifiers over individual names where possible, so tags survive staff changes.

## Enforcement

Enforce through policy-as-code (e.g. Azure Policy, AWS Config / tag policies, GCP Organization Policy, OPA/Conftest), the environment vending process, IaC modules, CI/CD pipeline checks and governance reviews. Non-compliant resources are surfaced in compliance reporting and, where practical, blocked at deployment.

## Relationship to CMDB, data catalogue and architecture governance

Naming and tags feed the CMDB/ITSM, data catalogue, enterprise architecture repository, cost management, security monitoring, lineage and AI governance. Consistent metadata enables automated discovery and impact analysis across:

```text
Business capability → Service → Application → Database → Integration → Report → AI service
```

## Target state

A common language for every technology asset: each is identifiable by purpose, owner, environment, classification, cost centre and lifecycle, and is discoverable, governed, auditable, cost-allocated, security-classified and AI-governed.

## Review questions

1. Do all proposed resource names follow the standard pattern, including environment and region codes, and fit provider length/character limits?
2. Is the service name used consistently across resources, the CMDB and architecture documentation?
3. Are all mandatory ownership, cost, environment, classification and lifecycle tags defined with real values for every resource?
4. Are tags applied through IaC modules or the vending process rather than manually, and are they validated in CI/CD?
5. Does the solution include AI resources, and are AI governance tags (owner, model, purpose, risk) populated?
6. For data stores, are data owner, steward, system-of-record and catalogue registration tags set?
7. For search indexes and vector stores, are source system, data owner, classification and lineage recorded?
8. For partner-built or temporary resources, are partner, contract reference, sponsor and expiry date tagged?
9. Is each resource group scoped to a single operational purpose?
10. Will any resource require an exemption from the tagging policy, and who approves it?
