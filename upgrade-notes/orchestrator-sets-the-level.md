### The orchestrator sets how urgent an item is

**Do:** If you run your own session as orchestrator, tell it to pass `--level important` (MCP: `level`) on an item you have to answer, and give it the current skill `orchestrator`.
**Where:** The instructions of that session.
**Otherwise:** An item it passes on without a level is `normal` and sends you no push. With the orchestrator on, what waits with it sends no push either. Your webhook still gets it.
