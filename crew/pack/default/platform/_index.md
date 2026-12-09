# Platform Standards

These pages describe an example set of platform architecture standards for cloud and hybrid workloads. They are written to be organisation-agnostic and cloud-vendor-neutral: adapt the terminology, thresholds, codes and named examples to your own environment before relying on them.

The Architect agent uses these standards when reviewing solution designs and delivery plans. Each page ends with review questions the Architect should ask when applying the standard.

## Pages

1. [Landing Zones](01-landing-zones.md) — the governed foundation every workload is deployed into.
2. [Subscription and Account Governance](02-subscription-and-account-governance.md) — accounts/subscriptions as ownership, billing and security boundaries.
3. [Environment Vending](03-environment-vending.md) — automated, compliant provisioning of new accounts/subscriptions.
4. [Networking](04-networking.md) — hub-and-spoke connectivity, addressing, routing, DNS, private access and workload mobility.
5. [Databases](05-databases.md) — selecting and governing relational and NoSQL data stores.
6. [Security](06-security.md) — zero trust, privileged access, secrets, vulnerability management and AI safeguards.
7. [Monitoring and APM](07-monitoring-and-apm.md) — observability, tracing, alert ownership and AI monitoring.
8. [Identity](08-identity.md) — workforce, workload, external and AI agent identities.
9. [Naming and Tagging](09-naming-and-tagging.md) — consistent resource names and mandatory metadata.

## How the standards fit together

- **Landing zones** provide the hierarchy into which **accounts/subscriptions** are placed.
- **Environment vending** creates those accounts/subscriptions with **networking**, **security**, **identity**, **monitoring** and **tagging** already applied.
- **Databases** and application workloads then inherit those controls rather than re-implementing them.
