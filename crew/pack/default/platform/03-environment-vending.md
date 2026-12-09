# Environment Vending

Environment vending (a "subscription/account vending machine") is the automated capability that creates compliant cloud accounts/subscriptions for projects, platforms, partners, AI workloads and business services. It replaces manual provisioning with a repeatable process so that every new account is operational and governed from day one.

Guiding idea: **provision once, govern everywhere.**

Typical implementations use infrastructure-as-code modules and pipelines (e.g. Azure subscription vending modules, AWS Control Tower Account Factory, GCP project factory, Terraform-based factories).

## Objectives

- Faster project and partner onboarding with less manual configuration.
- Consistent governance and fewer security gaps.
- Platform standards, cost visibility and operational readiness by default.
- AI governance controls applied automatically where relevant.

Vending should be the default route for project, development, production, partner, data platform, AI platform and sandbox accounts.

## What the vending process must configure

| Area | Requirement |
|------|-------------|
| Hierarchy placement | Automatically place the account in the correct node (Platform, Landing Zones, Sandbox, Decommissioned) based on workload type, so policy, security, monitoring and cost inheritance are correct. No manual step. |
| Policy | Assign guardrails at creation: tag enforcement, approved regions, encryption, posture management onboarding, logging, approved SKUs/sizes, monitoring baselines, approved network architecture and private endpoints. |
| Roles | Register business, technical, cost and support owners. Apply standard role templates (e.g. reader, contributor, owner, network contributor, security reader). Partner access via named external identities with just-in-time elevation — no permanent privileged partner access. |
| Network | Create the spoke network, peer/attach it to the hub, apply route tables and baseline network security rules. Validate connectivity before handover. |
| DNS | Integrate with private DNS zones, internal resolution, private endpoint DNS and hybrid DNS. |
| Logging and monitoring | Enable activity/audit logs and diagnostic settings, connect to the central log workspace and enable application monitoring where applicable. |
| Threat protection | Onboard posture management and workload protection (storage, databases, containers, secret stores) automatically — workload owners should not have to configure foundational security. |
| Cost tags | Apply `BusinessOwner`, `TechnicalOwner`, `CostOwner`, `BusinessUnit`, `Environment`, `Classification`, `Project`, `Programme`, `Service`, `Lifecycle`. Block deployment of untagged resources. |
| Container registry | Grant the workload identity pull access to the approved enterprise registry. Public registries are not production sources without explicit approval. |
| CI/CD connections | Create pipeline service connections using federated workload identity (e.g. OIDC from GitHub Actions, Azure DevOps, GitLab) with scoped role assignments. Avoid service principals with stored secrets. |
| Secret store | Create a secret store (e.g. Azure Key Vault, AWS Secrets Manager, GCP Secret Manager, HashiCorp Vault) with access control, logging, monitoring and private endpoint support. Secrets, certificates and keys never go in source code, pipelines, config files or documentation. |

Preferred pipeline authentication:

```text
Pipeline → Federated workload identity → Cloud account
```

## AI service controls

For accounts that will use hosted models, search/retrieval, agents, machine learning or vector stores, vending must record the AI owner, AI purpose, data classification, model provider and business sponsor, and automatically apply AI governance policies, monitoring, audit logging, cost monitoring and data protection controls.

AI solutions must consume governed data (system of record → data platform → search/retrieval → model) and must not connect directly to ungoverned source systems.

## Partner onboarding and handover

Every partner account records partner name, contract reference, business owner, technical owner and expiry date. Partner users authenticate with named external identities and MFA and follow organisational security policies.

Before a partner engagement closes:

- Access is reviewed and removed.
- Documentation, source code and runbooks are transferred.
- Infrastructure and operational ownership are transferred to named internal owners.

## Expiry management

Sandbox, proof-of-concept, partner and temporary project accounts must record `CreatedDate`, `ReviewDate` and `ExpiryDate`. The vending process should send expiry notifications, re-validate ownership, handle extension requests and run retirement workflows.

## Operational readiness validation

Before handover, each account passes automated validation:

| Area | Checks |
|------|--------|
| Governance | Policies and tags applied |
| Security | Posture management enabled, access configured |
| Monitoring | Logs connected, diagnostics enabled |
| Networking | Connectivity established, DNS resolving |

## Review questions

1. Will the solution's accounts be created through the vending process? If not, why, and how will the same controls be applied?
2. What workload type and hierarchy placement will be requested, and does that give the correct inherited policies?
3. Which owners and role templates will be registered at creation, and are any custom roles needed?
4. What network address space and connectivity is needed, and has it been requested from the address register?
5. How will CI/CD pipelines authenticate — is federated workload identity used rather than stored secrets?
6. Where will secrets, certificates and keys be stored, and how are they rotated?
7. Will container images come only from the approved registry?
8. If AI services are used, have AI owner, purpose, classification, model provider and sponsor been recorded?
9. For temporary or partner accounts, what are the expiry date and the handover deliverables (code, docs, runbooks, ownership)?
10. Has the readiness validation passed, and who signs off the handover to the delivery team?
