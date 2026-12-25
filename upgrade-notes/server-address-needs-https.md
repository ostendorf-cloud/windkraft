### The runner refuses a server address with `ws://` or `wss://`

**Do:** Replace `wss://` with `https://`, and `ws://` on `localhost` with `http://`. Other addresses need no change.
**Where:** The server address of the runner: `--server`, `WINDKRAFT_RUNNER_SERVER` or `server` in its config file. `runner check`, run with the settings of the service, finds it.
**Otherwise:** The runner does not start and names the scheme.
