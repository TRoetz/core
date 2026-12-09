# Identity

Identity is the primary security boundary. Security used to depend on network location, firewalls and trusted internal networks; cloud, SaaS, hybrid and AI architectures require a different approach: **identity is the new perimeter**.

Every access decision is based on identity, authentication, authorisation, risk, context and classification — not on assumptions about network location.

These standards apply to employees, contractors, partners, systems, applications, APIs, databases, service accounts, workload identities, AI agents, AI assistant extensions and machine-to-machine integrations. The goal is a zero trust identity ecosystem in which every action is **attributable, auditable, governed and reversible**.

## Principles

- **Identity-first security** — authenticate and authorise before granting access to any resource.
- **Every action is attributable** — to a person, service, application or AI agent. No anonymous operational activity.
- **Least privilege** — access is restricted, time-bound and reviewable.
- **No shared identities** — shared credentials destroy accountability; eliminate shared privileged identities.
- **Human accountability** — technology may act, but a human remains accountable. This matters even more for AI agents and automation.

## Enterprise identity provider

A single strategic identity provider (e.g. Microsoft Entra ID, Okta, Google Cloud Identity, Ping Identity, Keycloak) provides authentication, authorisation, identity governance, conditional access, privileged identity management, external collaboration and workload identities. It is the authoritative source for:

| Identity type | Covers |
|---------------|--------|
| Workforce | Employees and contractors |
| External | Partners and other external users |
| Application | Applications and APIs |
| Platform | Cloud services |
| AI | AI agents and AI services |

All modern platforms should integrate with it (SSO via OIDC/SAML, provisioning via SCIM) wherever practical.

## Managed workload identities

Platform-managed identities (e.g. Azure managed identities, AWS IAM roles, GCP service accounts with workload identity) are the default for cloud workloads: functions, workflow services, containers, web apps, automation and integration services.

```text
Approved:   Function → Managed identity → Secret store / service
Prohibited: Username + password / stored secret   (where a managed identity is available)
```

Benefits: no password storage, automatic credential rotation, smaller attack surface, better auditability.

## Privileged identity management

Govern elevated roles — top-level administrators, account/subscription owners, security, platform and AI platform administrators — with:

- **Just-in-time** access, granted only when required.
- **Approval workflows** for elevation.
- **Time-limited** permissions that expire automatically.
- **Strong MFA** for all privileged activity (phishing-resistant where possible).

This reduces standing privilege, insider risk and the impact of compromise.

## Conditional access

Evaluate context before granting access: user, device compliance, location, risk score and application type. Policies should enforce MFA (mandatory for privileged activity), prefer compliant managed devices, apply extra controls to external users, and govern access to AI capabilities. Every modern service should sit behind conditional access.

## Workload identities

Applications need identities independent of people — APIs, integration services, functions, message consumers and data platform integrations.

- Every workload identity has an owner, purpose, lifecycle and review schedule.
- Prefer managed identity, federated identity (e.g. OIDC workload identity federation) or certificate authentication.
- Avoid shared passwords and static credentials.

## External / partner identities

Use the identity provider's external collaboration capability (e.g. B2B guest accounts or federation). Partners authenticate with named identities, use MFA, are subject to conditional access and take part in access reviews. Every partner account has a sponsor, owner and expiry date.

Prohibited: shared partner accounts, generic contractor accounts, shared administrative accounts.

## Service principals / application credentials

Use only where a managed identity is unavailable — SaaS integrations, cross-tenant integrations, third-party integrations, external automation.

- Each has a named owner, business justification, review schedule and rotation strategy.
- Prefer federated credentials over client secrets.
- Where secrets are unavoidable: store in the secret store, rotate regularly, monitor usage.

## Break-glass accounts

Emergency accounts for identity platform failures must be highly restricted, monitored, documented and tested periodically. They are never used for routine administration, are excluded from normal operational processes, and are reviewed regularly. **Every use triggers an investigation.**

## Access reviews

| Scope | Frequency |
|-------|-----------|
| Privileged access | Quarterly |
| Partner/external access | Quarterly |
| Standard user access | Annually |
| Service principals and AI agents | At least annually and on change |

Outcomes are retain, modify or remove. Expired access must not linger.

## AI agent identities

AI agents can read information, query APIs, invoke services, create work items, trigger workflows and execute actions. **An AI agent must never operate anonymously; every AI action must be attributable.**

Each agent has:

- A business owner (outcomes), technical owner (implementation) and security owner (governance).
- A unique identity in the identity provider.
- A full audit trail.
- Least-privilege, explicitly scoped permissions.

```text
AI agent → Dedicated identity → Role assignment → Approved resource
```

Prohibited: shared AI credentials, generic service accounts, anonymous API keys, untraceable agent access.

Each AI action records agent identity, user context (on-behalf-of), timestamp, data accessed and outcome.

## Identity lifecycle

```text
Request → Approval → Provision → Operate → Review → Deprovision
```

- **Joiners** — access through approved processes.
- **Movers** — access changed when roles change.
- **Leavers** — access removed promptly.
- **Partners** — access expires automatically unless renewed.

## Identity and information governance

Access rights take account of information classification, business and data ownership, and regulatory requirements. Identity governance and information/data governance operate together.

Data and reporting platforms (e.g. Snowflake, Databricks, BigQuery, Power BI, Tableau) should use SSO federated with the identity provider, group-based role assignment and governed workspace permissions, with report access aligned to classification, business need and data ownership.

## Target state

A single enterprise identity model where every human, application, service, API and AI agent operates through an identifiable, governed identity. No shared identities. No anonymous automation. No untraceable AI actions. Every permission is justifiable and every privileged operation governed.

## Review questions

1. Does every user-facing component authenticate through the enterprise identity provider via SSO, and which protocol is used?
2. Which workload identities does the solution need, and is a managed or federated identity used for each instead of a secret?
3. Where a service principal or secret is unavoidable, who owns it, where is it stored and how is it rotated?
4. Which privileged roles are required to build and operate the solution, and are they just-in-time with approval?
5. Which conditional access policies apply (MFA, device compliance, location), including for external users?
6. How will partners and contractors be onboarded and removed, and who sponsors their accounts?
7. How is authorisation modelled — roles, groups, scopes — and how does it reflect data classification and ownership?
8. If AI agents act in the solution, does each have a unique identity, named owners, scoped permissions and an audit trail including user context?
9. How are joiner, mover and leaver events reflected in the solution's access, and how quickly?
10. What access reviews will cover the solution's users, privileged roles, service principals and agents, and how often?
11. Is there any shared, generic or anonymous account in the design, and how will it be eliminated?
