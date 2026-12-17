# Separate public file hosting from access to chat

Anyone with a file link can open it without signing in to chat. Built-in file hosting requires explicit opt-in and a positive file limit, even after an upgrade or restore. Turning it off takes existing links offline and refuses new uploads while preserving the files, their storage costs and access to chat.

The account response reports the effective policy in `localHosting`. A positive `limit` allows writes, and `readBase` gives the public base URL or `chat` for links relative to the chat address. Both clients suspend uploads on disconnect and refresh the policy on reconnect. Only servers without this field use the legacy `uploadLimit` alone.
