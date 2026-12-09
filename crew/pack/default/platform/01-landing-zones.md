# Landing Zones

A cloud landing zone is the governed foundation into which every cloud workload is deployed. It is not a single account or resource group; it is an operating model that combines:

- A governance hierarchy (e.g. management groups, organizational units, folders)
- Policy-as-code guardrails
- Identity controls
- Networking standards and shared connectivity
- Shared platform services
- Security baselines and posture management
- Cost management
- Monitoring standards
- DevSecOps integration
- Account/subscription governance

The landing zone exists so that workloads are deployed consistently, inherit security controls automatically, can be onboarded quickly, keep delivery partners inside approved boundaries, and have visible cost ownership. **No production cloud workload should be deployed outside the approved landing zone.**

## Tenant / organisation boundary

The top-level cloud tenant or organisation is the highest governance boundary. It hosts the identity provider, conditional access, privileged access management, security posture tooling, data governance tooling and organisation-wide policies.

- Prefer a **single strategic tenant/organisation** wherever practical — it centralises governance, unifies identity and reduces complexity.
- Projects and partners must not create independent tenants, separate identity platforms or standalone governance models without explicit architecture approval.

## Governance hierarchy

Group accounts/subscriptions into a hierarchy so that policy, access and cost controls are inherited (e.g. Azure management groups, AWS Organizations OUs, GCP folders).

```text
Root
├── Platform
│    ├── Management
│    ├── Connectivity
│    ├── Identity
│    └── Shared Services
├── Landing Zones
│    ├── Production
│    └── Non-Production
├── Sandbox
└── Decommissioned
```

| Node | Contains |
|------|----------|
| Platform | Shared services, identity, connectivity, monitoring and security tooling |
| Landing Zones | Business workloads, application, project and partner accounts |
| Sandbox | Prototyping, innovation and AI experimentation — non-production only |
| Decommissioned | Retired workloads awaiting final deletion |

## Policy guardrails

Guardrails enforce standards automatically rather than through manual compliance checks (e.g. Azure Policy, AWS SCPs and Config rules, GCP Organization Policy, OPA). The platform team owns policy definitions; workload teams inherit them.

Minimum guardrails:

- **Tagging** — mandatory ownership, cost, environment and classification tags (see Naming and Tagging).
- **Approved regions** — deployments restricted to approved regions.
- **Security baseline** — encryption, minimum TLS version, private endpoints, logging.
- **Identity** — workload (managed) identities and just-in-time privileged access.
- **Threat protection** — cloud security posture management enabled everywhere.

## Identity

Identity is the primary security boundary ("identity first"). The organisation's identity provider supplies authentication, authorisation, conditional access, external collaboration and identity governance.

- Use platform-managed workload identities wherever possible (e.g. Azure managed identity, AWS IAM roles, GCP service accounts with workload identity).
- Avoid usernames, passwords and long-lived service account keys.
- Partners access the cloud through named external identities, role-based access and just-in-time elevation. Shared accounts are prohibited.

## Connectivity

The standard topology is **hub and spoke**.

| Hub (platform) | Spokes (workloads) |
|----------------|--------------------|
| Private links to on-premises (e.g. ExpressRoute, Direct Connect, Cloud Interconnect), VPN, central firewall, DNS, routing | Applications, APIs, functions, databases |

Principles: no direct internet exposure without approval, private endpoints where possible, and all traffic routed through approved controls. See Networking for detail.

## Logging, monitoring and threat protection

- Every workload must be observable: platform activity/audit logs, resource diagnostics, centralised log storage and application telemetry (errors, warnings, traces, performance metrics, correlation IDs).
- Every account/subscription is onboarded to cloud security posture management and workload protection (e.g. Microsoft Defender for Cloud, AWS Security Hub/GuardDuty, GCP Security Command Center) covering storage, databases, containers and secret stores, and must report recommendations and vulnerabilities into governance reviews.

## Cost governance

- Every resource carries ownership and cost tags.
- Every account/subscription has a budget, cost alerts and forecasting.
- Costs must be attributable to business unit, programme, project and service to support showback/chargeback.

## Shared services

A dedicated shared-services account hosts reusable capabilities such as the container registry, central log workspace, monitoring, build agents, API gateway, messaging and integration components. Sharing reduces duplication and cost and improves security and manageability. Shared services must not host business workloads.

## Workload accounts and responsibility model

Each significant business solution (e.g. ERP, integration platform, AI platform, partner project) gets its own dedicated account/subscription.

| Platform team owns | Workload team owns |
|--------------------|--------------------|
| Landing zone, networking, identity, security baseline | Applications, APIs, functions, databases |

## AI workload placement

AI workloads (e.g. hosted LLM services, vector/semantic search, agents, vector stores, prompt catalogues) have extra governance, security and cost concerns and should be placed in a dedicated AI account/subscription with its own monitoring.

Each AI workload must define a business owner, technical owner, data owner, knowledge sources, classification and monitoring. AI services must respect data classifications and access controls (security trimming), maintain lineage and record consumption.

Approved consumption pattern — AI consumes governed information, not uncontrolled source systems:

```text
System of Record → Data platform → Data product → Search / retrieval index → AI model
```

## Target state

A governed hub-and-spoke platform where shared services are centralised, workloads are isolated, policies are inherited, costs are accountable, security is automated, AI is governed, partners operate within controlled boundaries, and delivery teams can deploy quickly without compromising standards.

## Review questions

1. Which landing zone node and account/subscription will each environment of this solution be deployed into, and has it been provisioned through the approved process?
2. Does any part of the design require a separate tenant, organisation or identity platform? If so, what is the justification and approval?
3. Which inherited guardrails (regions, encryption, TLS, private endpoints, tagging) does the solution rely on, and does it need any policy exemption?
4. How does the workload connect to the hub — and is any component directly exposed to the internet?
5. Which shared services (registry, API gateway, messaging, logging) will be consumed rather than duplicated?
6. Are workload identities used for all service-to-service access, with no stored passwords or long-lived keys?
7. Is the security posture tooling enabled for every resource type in the design, and who acts on its findings?
8. Is there a budget, alert threshold and cost attribution (business unit, project, service) for the solution?
9. Is the split of responsibilities between platform team and workload team documented and agreed?
10. If AI services are included, are they placed in the AI zone and consuming governed data products rather than source systems directly?
11. How will partners or contractors access the environment, and how is that access removed at the end of the engagement?
