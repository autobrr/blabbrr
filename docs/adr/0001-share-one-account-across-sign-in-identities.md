---
status: superseded by ADR-0008
---

# Share one account across sign-in identities

Each installation has one blabbrr account. OIDC determines who can open it. Creating separate accounts for provider identities would change who owns existing IRC connections and private history, so every admitted identity uses the same account.

[ADR 0008](0008-give-each-user-their-own-tenant.md) gives each blabbrr user their own tenant. A server with one user still lets every admitted identity reach that user.
