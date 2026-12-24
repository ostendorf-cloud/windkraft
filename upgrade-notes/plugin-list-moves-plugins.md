### The list of plugins moves plugins that a setup file or a person installed

**Do:** Run `windkraft hosts operation <host> logins --wait` once for each host that keeps a plugin of the list at an old ref or repository. A move deletes the saved options, secrets and data of the plugins of that marketplace.
**Where:** the command line tool `windkraft`
**Otherwise:** The host keeps the old version until the stored login or an outdated host is written again.
