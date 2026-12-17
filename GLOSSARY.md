# blabbrr

Devices signed in to blabbrr share one account and its chat history.

## Language

**blabbrr account**

The single account on a blabbrr server. It owns the networks, conversations, history and settings shared by every device that signs in.

_Avoid_ IRC account, provider identity

**Sign-in identity**

A person's identity at the configured provider. Several sign-in identities can have access to the same blabbrr account.

_Avoid_ separate blabbrr user

**Sign-in session**

Access granted to one device through a supported sign-in method. It can expire or be revoked independently of other sessions.
