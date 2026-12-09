# Secrets and Workload Identity Standards

Secrets, certificates, keys and application identities are among the highest-risk assets in any estate. Hard-coded passwords, shared service accounts, long-lived credentials, exposed certificates and uncontrolled automation identities are a common root cause of incidents.

> Eliminate secrets wherever possible. Where secrets are required, govern them.

Two capabilities underpin this standard:

- **Workload identity** — platform-issued identities for applications (e.g. Azure Managed Identity, AWS IAM roles, GCP service accounts with Workload Identity, Kubernetes workload identity federation, SPIFFE/SPIRE) backed by the organisation's identity provider.
- **Secrets store** — central management of secrets, certificates and encryption keys (e.g. Azure Key Vault, AWS Secrets Manager / KMS, Google Secret Manager / Cloud KMS, HashiCorp Vault).

These apply to functions, gateways, brokers, event routers, data platforms, AI services, vendor solutions, automation and legacy applications.

## 1. Principles

- **Secrets are enterprise security assets**, not application assets.
- **Identity instead of secret** — prefer workload identity over username and password.
- **Centralised** — secrets live only in approved secrets stores, with a single authoritative copy (no duplication).
- **Least privilege** — workloads access only the secrets they need.
- **Audit everything** — every access and change is logged.

## 2. Authentication preference

```text
Workload / managed identity
  -> Federated identity (e.g. OIDC federation for CI/CD and cross-cloud)
    -> Certificate
      -> Client secret (exception only)
```

Every workload identity has a business owner, technical owner, purpose and review schedule. Client secrets are exceptions that need justification.

## 3. Ownership and metadata

Every secret and certificate has a business owner (justification), technical owner (implementation), security owner (governance) and support owner. Record:

```yaml
name: erp-api-key
owner: Integration Platform Team
purpose: Outbound calls to ERP vendor API
application: finance-integration
environment: Production
classification: Confidential
expiryDate: 2027-06-01
```

Unowned secrets are not permitted. Secrets stores are tagged with business owner, technical owner, cost owner, classification and environment, and follow a naming convention such as `kv-<service>-<env>-<region>`.

## 4. Rotation and expiry

- Rotate secrets (API keys, client secrets, database and external credentials) at a frequency set by risk, classification and regulatory requirements; automate rotation wherever supported.
- Certificates (TLS, mutual TLS, API, signing, federation) have an owner, expiry date and documented renewal process; prefer automated issuance/renewal (e.g. ACME, platform-managed certificates).
- Alert at 90, 60 and 30 days before expiry. Expired certificates are not an acceptable operational risk.

## 5. Network access

Production secrets stores are not broadly reachable: use private endpoints/VPC endpoints, private DNS and restricted network rules. Any public access is minimised and explicitly justified.

## 6. Access control

- Role-based access with least privilege, explicit grants and periodic review.
- Separate data-plane roles (read a secret) from management roles (administer the store).
- Privileged access is time-limited and approved via a privileged access management (just-in-time) process.
- Segregation of duties: owners do not automatically receive unrestricted admin rights.

## 7. Audit and monitoring

Log secret reads, writes and deletions, certificate access and changes, role assignment changes and identity changes to central logging and the SIEM. You must be able to answer who accessed a secret, when, from which application, and what changed.

Alert on expiring secrets and certificates, authentication failures, access violations, privilege escalation and unusual access patterns.

## 8. Exposure prevention

Secrets must never appear in source code, repositories, configuration files, CI/CD logs, wikis, documents, email or chat. Enable secret scanning (e.g. GitHub secret scanning, Gitleaks, TruffleHog) with push protection, and treat any exposed secret as compromised: revoke and rotate immediately.

## 9. AI-specific rules

Prompts are not secret stores. Never put secrets in prompts, system prompts, agent instructions, prompt templates, chat history or retrieval (RAG) knowledge sources. For example, a prompt containing a connection string or `apikey=...` is prohibited.

Every AI agent uses a **dedicated identity** (workload identity where possible), least-privilege access and auditable calls:

```text
AI agent -> Workload identity -> Business API -> (API fetches any secrets from the secrets store)
```

Shared credentials, shared service accounts, generic API keys and embedded secrets are prohibited for agents.

## Review questions

- Which credentials does this solution need, and which of them can be replaced by workload identity or federated identity?
- Where are any remaining secrets and certificates stored, and is there exactly one authoritative copy of each?
- Does every secret, certificate and workload identity have a named owner, purpose, classification and expiry/review date?
- How and how often are secrets rotated, and is rotation automated?
- How are certificates renewed, and are expiry alerts configured before they lapse?
- Is the secrets store reachable only over private networking, and who has management vs read access?
- How do CI/CD pipelines authenticate to cloud environments — is OIDC federation used instead of stored deployment secrets?
- Is secret scanning with push protection enabled on the repositories, and what is the response process for a leaked secret?
- Are access logs for secrets and identity changes flowing to central monitoring with alerts on anomalies?
- Do any prompts, agent instructions or knowledge sources contain credentials, and does each AI agent have its own least-privilege identity?
