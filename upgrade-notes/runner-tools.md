### Runner hosts install ripgrep and jq

**Do:** If you customized the Ubuntu apt sources, make sure Universe is enabled before you choose Update.
**Where:** In the apt sources of each Ubuntu runner host.
**Otherwise:** apt cannot install ripgrep and the packages step fails.
