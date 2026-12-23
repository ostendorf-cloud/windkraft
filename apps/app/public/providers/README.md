<!-- SPDX-License-Identifier: Elastic-2.0 -->

# Provider logos

On 2026-12-23 the owner decided to show the logos of the vendors, although the terms do not clearly allow it.
`ProviderLogo.vue` shows them. Each file is byte for byte as the vendor publishes it, only its name changed.
`-light` is the file for the light theme.

Downloaded on 2026-12-23:

| File                 | Source                                                                                                                                                                                | SHA-256                                                            |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------ |
| `claude.svg`         | `Claude Spark - Clay.svg` in the ZIP behind https://www.anthropic.com/press-kit, folder `Anthropic logos/Claude logos/3 Claude Spark/SVG`                                             | `6d53db4be375e899c937c26cf16684a80d6e869b1928d72b37748bef2560e219` |
| `codex-light.svg`    | `extension/resources/blossom-black.svg` in the package of the VS Code extension `openai.chatgpt` ("Codex – OpenAI's coding agent", verified publisher OpenAI), version 26.51218.51550 | `8652777b55544c572ba445dd230a90c2e248611e92eaa77de5805e8d0561fc30` |
| `codex-dark.svg`     | `extension/resources/blossom-white.svg` in the same package                                                                                                                           | `c6d12166686ed8c6b5b86f7eb7b5315c0b1b2fc7494e401b67ebb91f6c89dd95` |
| `antigravity.svg`    | https://antigravity.google/assets/brand/logos/antigravity-symbol-full-color.svg, from https://antigravity.google/press/                                                               | `5702c3b196363948b950b853f98d773c6cb37d34bef6dff8e54dd742a5101c1f` |
| `opencode-light.svg` | https://opencode.ai/brand/files/opencode-logo-light.svg, from https://opencode.ai/brand                                                                                               | `0192e1384d474d2d2d4fef81c02bf6aa0d75d2d47b28a529e86c01a1664c842a` |
| `opencode-dark.svg`  | https://opencode.ai/brand/files/opencode-logo-dark.svg, from the same page                                                                                                            | `c6e736136fe3c57f98ea73228907c6ac7cc1ced6216ddef1feb637d84737a2b5` |

The names and logos belong to their owners, and the license of this repository does not cover them.

## Terms, read on 2026-12-23

- Anthropic: the [Trademark Guidelines](https://www.anthropic.com/legal/trademark-guidelines) allow the marks only as
  permitted and in materials approved beforehand.
- OpenAI: the [brand page](https://openai.com/brand/) allows the logos of Codex and the Blossom only under its usage
  terms or with separate permission. Its Codex logo is the Blossom with the word Codex. The file here is the Blossom
  alone, as in OpenAI's own extension.
- Google: the [press page](https://antigravity.google/press/) offers the Antigravity icons for download. No terms that
  permit their use were found.
- OpenCode: the [brand page](https://opencode.ai/brand) offers the logo for download. The logo is a trademark of
  Anomaly and must not suggest that Anomaly endorses or sponsors the product.

## Replace a logo

Put the unchanged file of the vendor here under the same name, and write its source and its checksum
(`sha256sum`) into the table. Look at it in the light and in the dark theme.
