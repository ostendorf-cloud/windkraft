### Linux runners run agents in a box

**Do:** Upgrade the server first, then each runner. On a host set up over SSH, run Update. On a host you set up yourself, install `bubblewrap`, remove `RestrictSUIDSGID=true` and `ProtectKernelTunables=true` from the unit and follow [the steps of the upgrade page](https://github.com/ostendorf-cloud/windkraft/blob/main/docs/05.operations/1.upgrade.md#agents-run-in-a-box). On macOS, or a host that cannot build a box, set `allow_without_boundary`. A host that signs with GPG needs SSH signing.
**Where:** Runners in the web app, and the host of each runner
**Otherwise:** The runner refuses runs.
