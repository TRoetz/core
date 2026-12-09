# Security

Security is a foundational architectural capability for every platform, service, application, integration, dataset, report, AI system and cloud workload. It is not a separate delivery phase; it is built into architecture, design, development, infrastructure, data platforms, operations and AI from the start.

The model is **zero trust — never trust, always verify**. Assume networks, devices, credentials and applications may be compromised, and base access decisions on identity, device trust, context, classification and risk rather than network location. These standards apply equally to cloud, on-premises, data, integration, AI, SaaS and partner solutions.

## Principles

- **Security by design** — security requirements are part of architecture from inception; they cannot be bolted on later.
- **Zero trust** — every request is authenticated, authorised and validated.
- **Least privilege** — users, systems, applications and AI agents get the minimum permissions needed.
- **Assume breach** — design to limit blast radius, privilege escalation and data exposure.
- **Defence in depth** — layered identity, network, endpoint, data and monitoring controls.
- **Security follows information** — controls travel with the data regardless of platform, location, integration method or AI consumption.

## Privileged access management

Privileged accounts are among the highest risks. Scope covers cloud, database, data platform, reporting, infrastructure, security and AI platform administrators, plus service accounts.

- **Just-in-time** — privilege granted only when needed.
- **Just-enough** — only the privileges the task requires.
- **Approved and audited** — elevation is approved and logged.
- **Time-limited** — permissions expire automatically.

Use a privileged identity/access management capability (e.g. Microsoft Entra PIM, AWS IAM Identity Center with temporary elevation, GCP Privileged Access Manager, CyberArk, HashiCorp Boundary) for role activation, time-bound access, approval workflows, risk monitoring and access reviews.

Prohibited: shared administrator accounts, permanent top-level administrator access, shared service credentials.

## Cloud security posture and threat protection

A posture management and workload protection capability (e.g. Microsoft Defender for Cloud, AWS Security Hub + GuardDuty, GCP Security Command Center, Wiz, Prisma Cloud) provides vulnerability management, posture assessment, threat detection, recommendations and compliance monitoring.

Coverage: every account/subscription, plus databases, storage, secret stores, containers, virtual machines, CI/CD pipelines and AI workloads where applicable. Every account must be onboarded, generate recommendations and participate in security reviews. No account operates outside this coverage without approval.

## SIEM

A central Security Information and Event Management platform (e.g. Microsoft Sentinel, Splunk, Google Security Operations, Elastic Security) provides security monitoring, central logging, detection, alerting, investigation and analytics.

Integrate: cloud platforms, posture tooling, identity provider, firewalls, VPNs, hybrid orchestration, data and reporting platforms, secret stores and AI platforms. Security events — authentication failures, privilege escalation, suspicious activity, policy violations, exfiltration attempts — are retained and searchable.

## Secret management

Store secrets, certificates, API keys, tokens and encryption keys in a managed secret store (e.g. Azure Key Vault, AWS Secrets Manager/KMS, GCP Secret Manager/Cloud KMS, HashiCorp Vault).

- Access is role-based, logged and audited.
- Use private endpoints, private DNS and restricted network access where practical.
- Never store secrets in source code, configuration files, pipelines or documentation.

## Workload identities

Platform-managed workload identities (e.g. Azure managed identities, AWS IAM roles, GCP service accounts with workload identity federation) remove stored passwords and manual rotation.

```text
Function / app / container → Workload identity → Secret store or service
```

Prefer them for functions, web apps, workflow services, containers and automation. Avoid embedded credentials, shared service accounts and username/password authentication where an alternative exists.

## Least privilege and access reviews

Applies to users, groups, applications, APIs, workload identities, partners and AI agents. Permissions are role-based, time-bound where appropriate and reviewed regularly for necessity, ownership and risk.

## Private connectivity

```text
Application → Private endpoint → Platform service
```

Preferred for databases, storage, secret stores, data platforms, search and AI services — reduces attack surface and supports compliance.

## Vulnerability management

Continuously scan, patch, manage configuration and review security across servers, databases, containers, applications, infrastructure-as-code and AI services. Critical vulnerabilities have defined remediation targets, and vulnerability metrics are reported regularly.

## Security event logging

Log at least: authentication, privileged access, firewall changes, policy changes, security group changes, secret store access, AI service activity and data access. Retain per organisational and regulatory requirements and feed into the SIEM and audit processes.

## Environment separation

```text
DEV → TEST → UAT → PROD
```

Each environment has separate access controls, deployments, monitoring and secrets. Production changes follow approved release processes. Production data is not copied to lower environments unless approved and appropriately protected (e.g. masked).

## AI security safeguards

Applies to hosted models, search/retrieval, copilots, agents, vector stores, prompt libraries and RAG platforms.

- **Data protection** — AI respects classifications, information governance policies and access controls.
- **Security trimming** — AI only returns information the user is authorised to see; it never bypasses permissions.
- **Prompt protection** — prompts containing sensitive information may need logging, retention, classification and audit.
- **Output governance** — AI output is not authoritative; it must be explainable and traceable, and a human remains accountable.
- **Connectivity** — system of record → data product → search/retrieval → model; no direct access to uncontrolled production databases.
- **Monitoring** — prompt usage, knowledge source access, data consumption, agent actions and security events.

## Data exfiltration protection

Combine data classification, data loss prevention, threat detection, SIEM, private connectivity and firewall policies to stop confidential and restricted data leaving approved boundaries. AI systems must not be able to export information outside those boundaries.

## Classification inheritance

Classification stays attached as information flows:

```text
System of record → Data product → Report → AI assistant
```

## Ownership model

| Role | Accountable for |
|------|-----------------|
| Business owner | Risk acceptance |
| Technical owner | Implementation |
| Security owner | Controls and monitoring |
| Support owner | Operational response |

## Review questions

1. Has a threat model been produced for the solution, and which threats are mitigated, accepted or open?
2. Who are the business, technical, security and support owners, and who can accept residual risk?
3. Which privileged roles does the solution need, and are they just-in-time, approved and time-limited?
4. Is every resource type covered by posture management, and are its findings triaged before go-live?
5. Which security events will the solution send to the SIEM, and are detection rules or alerts needed?
6. Where are secrets, keys and certificates stored, who can access them and how are they rotated?
7. Are workload identities used everywhere, with no embedded credentials in code, config or pipelines?
8. How are environments separated, and will any production data reach non-production? If so, how is it protected?
9. How are vulnerabilities in code, dependencies, containers and IaC scanned, and what are the remediation targets?
10. What is the data classification, and how do controls (encryption, private access, DLP) follow the data downstream?
11. If AI is involved, how are security trimming, prompt logging, output accountability and agent action monitoring implemented?
