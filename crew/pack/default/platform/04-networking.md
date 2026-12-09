# Networking

Networking is the secure foundation all digital services run on. These standards establish a consistent, secure, scalable and supportable network across cloud platforms, on-premises data centres, SaaS and data platforms, integration and AI services, and partner connectivity. They are mandatory for all workloads in managed environments.

The network must support zero trust, service isolation, operational resilience, regulatory compliance, partner connectivity, data and AI governance, and future cloud adoption.

## Principles

- **Secure by default** — assume a hostile environment; being on an internal network never grants trust on its own.
- **Connectivity through governance** — use approved pathways; no ad hoc connectivity between applications.
- **Least-privilege networking** — permit only approved flows; block everything else.
- **Platform before project** — deliver networking as reusable platform services, not per-project builds.
- **Private connectivity preferred** — minimise public internet exposure.
- **Observe everything** — all significant network activity is logged and monitored.

## Hub-and-spoke topology

| Hub (shared) | Spokes (workloads) |
|--------------|--------------------|
| Central firewall, private DNS, VPN gateways, private on-premises links (e.g. ExpressRoute, Direct Connect, Cloud Interconnect), network virtual appliances, shared routing, bastion/jump services | ERP, integration platforms, data platform connectivity, AI services, partner solutions |

```text
On-premises
     │
Private link / VPN
     │
  Hub network
 ┌───┼────┐
 ▼   ▼    ▼
App  AI  Integration
spoke spoke spoke
```

Benefits: centralised security, simpler routing and operations, consistent governance, easier onboarding (e.g. Azure hub-spoke or Virtual WAN, AWS Transit Gateway, GCP shared VPC / Network Connectivity Center).

## IP address management (IPAM)

Without IPAM you get address conflicts, overlap, routing problems and project delays.

- Every network uses approved, unique, documented ranges registered in the authoritative IPAM register or tool, owned by the network team.
- Each virtual network records address space, purpose, environment, owner, hierarchy node and account.
- No workload allocates address ranges independently.

## Subnet sizing

Size for growth, not just today's needs, and separate functions (application tier, data tier, private endpoints, integration, AI) into their own subnets. Always reserve address space for expansion.

| Subnet category | Example size |
|-----------------|--------------|
| Shared services | /24 |
| Application services | /26 |
| Container platforms | /27 (larger if the platform assigns an IP per pod/task) |
| Private endpoints | /28, dedicated |

## Routing

- Traffic routes through approved central controls.
- **East-west** (spoke-to-spoke) traffic is not permitted without governance approval.
- **North-south** (internet) traffic passes through approved security controls.
- Custom/user-defined routes are centrally managed; changes require architecture review.
- Routing is documented and discoverable.

## Firewalls

Use the approved central firewall (e.g. Azure Firewall, AWS Network Firewall, GCP Cloud NGFW, or a third-party NGFW appliance) to inspect and control inbound, outbound and east-west traffic and provide threat protection.

- All firewall activity is logged to the central log platform and SIEM.
- Every rule has a documented owner and justification and is reviewed periodically.

## DNS

- DNS is centrally managed and supports cloud workloads, on-premises systems, hybrid services, private endpoints and partner connectivity.
- Private endpoints use private DNS zones.
- Records have ownership, lifecycle and documentation.

## Private endpoints

Reach platform services (secret stores, storage, SQL databases, data platforms, AI services) privately rather than over the public internet:

```text
Application → Private endpoint → Platform service      (preferred)
Application → Public internet  → Platform service      (avoid)
```

This reduces the attack surface and simplifies compliance.

## Ingress and egress

- **Ingress** is approved, inspected, monitored and least-privilege (e.g. through a WAF / application gateway).
- **Egress** is controlled, monitored and follows approved routes; internet access is restricted wherever practical.
- Activity is observable through firewall logs, network flow logs and security monitoring.

## Hybrid connectivity

| Pattern | Use |
|---------|-----|
| Dedicated private link | Strategic, high-volume or latency-sensitive services |
| Site-to-site VPN | Lower-volume workloads |

Hybrid links must be encrypted, monitored and on approved pathways, and each requires architecture approval, a security assessment and a named owner.

## Partner network access

Partners reach approved resources through named external identities, not network-level trust:

```text
Partner → External identity (SSO + MFA) → Approved cloud resources
```

Partners access only what they need, under least privilege, through approved methods. Shared VPN credentials, shared accounts and broad network access are prohibited. Access has expiry dates, review cycles and automatic removal.

## AI service connectivity

```text
Data product → Private endpoint → Search / retrieval → AI model
```

AI networks must support security trimming, classification controls, auditability and lineage, and AI services should be logically separated from production operational networks.

## Data exfiltration controls

Protect customer, financial, employee, regulated and restricted information from leaving approved boundaries using private endpoints, outbound firewall rules, threat detection, data classification and data loss prevention. AI platforms must not export classified information, bypass classification controls or circumvent governance. Significant data transfers are logged, traceable and reviewable.

## Logging and auditability

Every network component produces telemetry: firewall, flow, DNS, VPN and private-link logs, plus route changes. The organisation must always be able to answer **who** changed a rule, **when**, and **why**.

## Workload mobility (hybrid estates)

Where workloads run across multiple data centres and cloud, treat location as a deployment concern rather than a networking constraint. A hybrid orchestration / cloud management platform sits above the hosting infrastructure and handles placement, lifecycle, DR orchestration and capacity, so workloads can move between approved locations without application redesign.

**Principle: the subnet is a route, not a wire.**

- A **mobile subnet** is a routed prefix (e.g. `10.50.10.0/24`) that is advertised (e.g. via BGP over SD-WAN) only from the location currently hosting the workload. Only one active advertisement exists at a time.
- On failure, the advertisement is withdrawn at the failed site and started at the surviving site; routing reconverges and clients keep using the same addresses — no renumbering, no DNS changes, no application config changes.
- Prefer **site affinity with disaster-triggered mobility**: workloads stay at their preferred site and move only for site failure, major infrastructure failure, controlled failover or maintenance.
- Use separate mobility pools per workload group (e.g. finance, customer services, integration, AI) so each can fail over independently and load can be distributed across sites.
- Prefer route mobility over DNS mobility: no propagation delay, no record changes, no client cache issues.
- Monitor active advertisements, BGP and SD-WAN state, workload placement, site health and failover events.
- Mobility must never bypass firewall, IDS/IPS, logging or classification controls, and must preserve lineage, security boundaries and integration endpoints for consuming data and AI services. All routing changes are auditable.

## Review questions

1. Which spoke will host the solution, and what address ranges are needed? Are they registered in IPAM and free of overlap with on-premises and partner networks?
2. Are subnets sized for growth and separated by function, with a dedicated private endpoint subnet?
3. Does the solution require any spoke-to-spoke (east-west) traffic? If so, what is the justification and inspection point?
4. Which components accept inbound traffic, and how is it inspected (WAF, firewall) and restricted?
5. What outbound internet access is required, to which destinations, and is it routed through the central firewall?
6. Are all platform services (storage, databases, secret stores, AI) reached via private endpoints with private DNS?
7. Does the solution need hybrid connectivity to on-premises or third parties, and has it been approved and security-assessed?
8. How will partners and support staff reach the environment without shared credentials or broad network access?
9. What new firewall rules or routes are needed, who owns them, and when will they be reviewed?
10. What controls prevent classified data leaving approved boundaries, including via AI services?
11. Are firewall, flow and DNS logs flowing to the central log platform so that changes and traffic can be audited?
12. For hybrid workloads, what is the failover approach — does it rely on route mobility or DNS changes, and has it been tested?
