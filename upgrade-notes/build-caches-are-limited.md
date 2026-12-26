### A runner limits its build caches and takes no work on a nearly full disk

**Do:** Run Update on every host that was set up from the web app. On a host with less than 10 GiB free, run `sudo rm -rf /var/lib/windkraft/.cache/go-build` there first. On another runner, remove `~/.cache/go-build` of its user when that user does not build with Go themselves.
**Where:** The page Runners, in the menu of the card of the host.
**Otherwise:** The old Go build cache stays on the disk. A runner with less free than the smaller of 10 GiB and 5 % of the disk takes no work.
