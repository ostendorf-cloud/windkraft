### Runner protocol 5 confirms the exact commit before a push

**Do:** Upgrade the server and every runner together.
**Where:** The server and all runner hosts.
**Otherwise:** The server closes a connection with a different protocol version with code 4002. That runner cannot take work.
