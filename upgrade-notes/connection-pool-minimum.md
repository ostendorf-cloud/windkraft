### The server refuses a connection pool of one

**Do:** Remove `pool_max_conns=1` from the connection string, or set it to 2 or more. Without the parameter nothing changes.
**Where:** `WINDKRAFT_DATABASE_URL`
**Otherwise:** `server serve` does not start and names the setting. With one connection the scheduler never started a run.
