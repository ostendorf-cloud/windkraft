### The server and the runners speak protocol 4 and do not work with older ones

**Do:** Upgrade the server and every runner together. To keep resumed agent sessions, also set `WINDKRAFT_RESUME_SESSIONS=true` on the server.
**Where:** Every runner host and the environment of the server.
**Otherwise:** The server refuses an older runner with code 4002 and it takes no run, a new runner does not work with an older server, and every run starts a fresh agent process.
