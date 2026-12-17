# Share encrypted upload credentials across the blabbrr account

Under [ADR 0001](0001-share-one-account-across-sign-in-identities.md), a destination set up on one device should work on every device signed in to the account. The server stores its credentials encrypted, and each device keeps its own approval for the recipient. We prefer short-lived grants, but some services require the authorized device to receive a reusable token for a direct upload.
