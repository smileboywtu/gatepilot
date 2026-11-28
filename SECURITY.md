# Security & Responsible Use Policy

## Authorized Testing Only

**GatePilot** is designed strictly for **authorized security assessment, defense-strength evaluation, and anti-abuse hardening** of applications and infrastructure that you own or have explicit written permission to test.

- Never run GatePilot against third-party applications, APIs, or domains without prior authorization.
- Always configure **Guardrails** (scope allowlists, rate/request budgets, and **Traffic Dyeing** headers) before evaluating staging or production environments.
- GatePilot is engineered to verify *whether a defense boundary can be bypassed* and stop at the verification threshold — never to cause denial of service, SMS/email flooding, or data pollution.

## Reporting a Vulnerability

If you discover a security vulnerability within GatePilot itself, please do **not** open a public issue. Instead, report it privately via GitHub Security Advisories (or contact the maintainers directly) with reproduction steps so we can address it promptly.
