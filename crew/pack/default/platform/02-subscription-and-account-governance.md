# Subscription and Account Governance

Cloud accounts/subscriptions/projects (e.g. Azure subscriptions, AWS accounts, GCP projects — referred to here as "accounts") are the primary operational, billing, security and ownership boundary. Every cloud resource must live in an approved account, and no account may be treated as an unmanaged container for hosting services.

Accounts provide workload isolation, environment segregation, partner separation, financial accountability and a point at which governance (hierarchy placement, policy, role-based access, posture management and monitoring) is inherited.

Every account must have business, technical and financial accountability, security and governance controls, and a managed lifecycle.

## Principles

- **Ownership before deployment** — no account is created, and no resource deployed, without named owners.
- **Accountability over technology** — an account exists to support a business service, platform capability or delivery initiative.
- **Least privilege** — people get only the access their role requires.
- **Automation first** — accounts are created through the automated vending process (see Environment Vending); manual creation is the exception.
- **Policy-driven governance** — controls are enforced by hierarchy, policy, access control, posture management and monitoring baselines.
- **Managed lifecycle** — accounts are created, operated, reviewed, archived and retired through a defined process.

## Account types

| Type | Purpose | Example contents | Key rules |
|------|---------|------------------|-----------|
| Shared services | Capabilities consumed by many workloads | Container registry, messaging, API gateway, shared container runtime, shared monitoring | No business workloads |
| Connectivity | Enterprise networking | Hub network, firewall, private on-premises links, VPN gateways, private DNS | Networking resources only — never applications |
| Identity | Identity capabilities | Identity automation, authentication services, identity governance | Owned by the identity function |
| Security | Shared security tooling | Posture management, SIEM, security automation | Owned by security operations |
| Management | Platform management | Central log workspace, monitoring, patch management, automation | Owned by platform engineering |
| Development | Engineering activity | Dev APIs, functions, databases | No production data; relaxed scale but full security standards |
| Non-production | Test, UAT, staging, performance | Pre-production copies of services | Should closely mirror production |
| Production | Live business services | Production workloads | Full security, monitoring, backup and DR standards; enhanced monitoring; budget controls; named business owner |
| Data | Enterprise data platforms | Ingestion, transformation, data products, analytics | Data governance, classification and lineage controls |
| AI | Enterprise AI capabilities | Hosted models, search/retrieval indexes, agents, vector stores, prompt libraries | Human accountability, model inventory, lineage, classification |
| Partner | Isolated delivery partner environments | Partner-built solutions | Full landing zone, networking, DevSecOps and security baselines |
| Sandbox | Experiments and proofs of concept | Prototypes, evaluations | No production services, no restricted data, mandatory expiry |

AI accounts should follow the governed consumption pattern: systems of record → data platform → search/retrieval → AI model. AI workloads must not connect directly to unmanaged information sources.

## Mandatory account metadata

| Attribute | Responsibility / meaning |
|-----------|--------------------------|
| Business owner | Service outcomes, budget justification, prioritisation |
| Technical owner | Architecture, support, operations, security compliance |
| Cost owner | Budget tracking, forecasting, chargeback approval |
| Environment | DEV, TEST, UAT, PROD, POC, Sandbox |
| Data classification | Highest classification expected (e.g. Open, Internal, Sensitive, Confidential, Restricted); drives security, monitoring and access controls |
| Support model | Operational support team, escalation path, partner contacts, after-hours cover |

## Required tags

| Group | Tags |
|-------|------|
| Ownership | `BusinessOwner`, `TechnicalOwner`, `CostOwner`, `SupportGroup` |
| Financial | `CostCentre`, `BusinessUnit`, `Programme`, `Project` |
| Governance | `Environment`, `Classification`, `Lifecycle`, `ManagedBy` |
| AI (where applicable) | `AIEnabled`, `AIOwner`, `ModelProvider`, `RiskClassification` |
| Lifecycle | `CreatedDate`, `ReviewDate`, `ExpiryDate` |

## Minimum policy baseline

Every account inherits at least:

- **Security** — encryption enabled, TLS enforced, posture management enabled, secrets in a managed secret store.
- **Identity** — workload identities preferred, MFA enforced, just-in-time privileged access.
- **Monitoring** — activity/audit logs enabled, central log integration, diagnostic settings enabled.
- **Networking** — approved regions, private endpoints preferred, approved connectivity patterns.
- **Cost** — budgets configured, cost alerts, tag compliance.
- **AI (where applicable)** — approved model providers and regions, classification enforcement, retention rules, monitoring.

## Lifecycle

```text
Request → Approval → Provision → Operate → Review → Archive → Retire
```

- Review each account at least annually for ownership, cost, security, relevance and compliance.
- Retire accounts when projects complete, services are decommissioned, partners disengage or platforms are replaced.

## Target state

Accounts are fully governed operational boundaries that can be provisioned automatically, governed consistently and onboarded quickly, while maintaining security, compliance, cost visibility and architectural alignment.

## Review questions

1. Which account type(s) will the solution use for each environment, and are they the correct type for the workload?
2. Who are the named business, technical and cost owners, and have they accepted those responsibilities?
3. What is the highest data classification the account will hold, and do the account's controls match it?
4. Is any business workload being placed in a shared services, connectivity or management account?
5. Will development or test environments ever hold production data? If so, how is it masked or approved?
6. Are all mandatory tags (ownership, financial, governance, lifecycle and, where relevant, AI) defined for the account and its resources?
7. Does the solution need any exemption from the minimum policy baseline, and who approves it?
8. What is the support model — support team, escalation path, after-hours cover and partner contacts?
9. For sandbox, proof-of-concept or partner accounts, what is the expiry date and what happens to the assets at expiry?
10. When and how will this account be reviewed, archived and retired at the end of the solution's life?
