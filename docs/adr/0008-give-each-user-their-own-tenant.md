# Give each user their own tenant

A server can have several blabbrr users. Each user's networks, history, settings, uploads, push signing key and encryption key live in their own folder under `users/<id>/`, and a separate control plane in `auth.db` holds the users, sign-in sessions, linked sign-in identities and IRC tokens. The control plane uses standard SQL behind `control.ControlStore` so that a hosted deployment can move it to PostgreSQL while each tenant stays a SQLite file.

A sign-in identity links to one user. On a server with one user, an identity that is not linked yet still reaches that user, as it did under [ADR 0001](0001-share-one-account-across-sign-in-identities.md), so an upgrade keeps working. Once a second user exists, an unlinked identity is refused unless the server provisions a new user for it. A provider restriction that admits only one person still sends that person to the oldest admin.

## Considered Options

- **One database with a user column on every table.** Every query, search index, retention rule, backup and export would have to filter by user, and one missed filter would show a person someone else's private chat. Separate files make that mistake impossible and let an operator back up, move or delete one user as a folder.
- **One database per user for sign-in too.** Signing in has to find the user before any tenant opens, and sessions, identities and tokens must stay unique across the server.

## Consequences

The first start of a new build moves a single-user `data/blabbrr.db`, its key file and its uploads into the first user's folder and copies the account, its live sessions and its provider identities into `auth.db`. Commands that read one user's data, such as `storage` and the importers, work on a folder that has not moved yet in place, so only the server moves data.
