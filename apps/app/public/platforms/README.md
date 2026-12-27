<!-- SPDX-License-Identifier: Elastic-2.0 -->

# Platform logos

On 2026-12-26 the owner decided to show what a runner runs on: the real logo where its terms allow it, in one color,
and a symbol where they do not. `PlatformLogo.vue` shows them. Each file is byte for byte as its source publishes it,
only its name changed. `-light` is the file for the light theme.

Downloaded on 2026-12-26:

| File                   | Source                                                                                                                        | SHA-256                                                            |
| ---------------------- | ----------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------ |
| `kubernetes-light.svg` | `cncf/artwork`, `projects/kubernetes/icon/black/kubernetes-icon-black.svg`, commit `40e2e8948509b40e4bad479446aaec18d6273bf2` | `8093d087ca1f204e2cda36fcb566a8ca6243188a48b6e546dd0103a19af5cae4` |
| `kubernetes-dark.svg`  | `cncf/artwork`, `projects/kubernetes/icon/white/kubernetes-icon-white.svg`, the same commit                                   | `d569b160f7482362cb6369447d77ddf02909e4072b60509329992d0a86106157` |
| `linux.svg`            | `simple-icons/simple-icons`, `icons/linux.svg`, commit `521c96fd04b0ea93034db8715eda5a4de27a58bb`                             | `7e55f2779ae11a83c9dad2d0414a65d8ca7867d0716ce58bfe41ed299ae1447f` |

The names and logos belong to their owners, and the license of this repository does not cover them.

## Terms, read on 2026-12-26

- Kubernetes: the [Linux Foundation guidelines](https://www.linuxfoundation.org/legal/trademark-usage) and the
  [guidelines of the CNCF artwork](https://github.com/cncf/artwork/blob/main/LICENSE.md) allow marks that truthfully
  say what software works with, and not in a way that implies an endorsement. A logo comes from the official versions
  and its color is not changed. So these are the official black and white files, never recolored.
- Linux: Tux by Larry Ewing, made with The GIMP. He allows use and change when he is named if someone asks
  ([source named by the Linux Foundation](https://www.linuxfoundation.org/legal/the-linux-mark),
  [kernel note](https://kernel.org/doc/Documentation/images/COPYING-logo)). The drawing is from
  [Simple Icons](https://github.com/simple-icons/simple-icons) (CC0). The app inverts it in the dark theme.
- WSL: the [Microsoft guidelines](https://www.microsoft.com/en-us/legal/intellectualproperty/trademarks) allow no logo
  or icon without a license, but the name in text. So WSL has a symbol of Lucide and no file here.

## Replace a logo

Put the unchanged file of the source here under the same name, and write its source and its checksum
(`sha256sum`) into the table. Look at it in the light and in the dark theme.
