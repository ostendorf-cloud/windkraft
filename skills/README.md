# Skills of windkraft

The reference skill set of windkraft. An installation points its skills repository at this repository, or at its own repository that has skills of the same names, and pins a commit or a tag in Settings.

## Layout

One directory per skill, named like the skill, with a `SKILL.md` that starts with front matter (`name`, `description`).

- `windkraft-core`: the rules of every step. The runner always loads it first and puts it at the start of the brief. Its body has at most 4000 characters.
- `windkraft-triage`, `windkraft-research`, `windkraft-plan`, `windkraft-implement`, `windkraft-review`, `windkraft-security`, `windkraft-open-pr`: the rules of the step of the same name in the default workflows. The runner lists their files at the end of the brief.

A step names its skills in the workflow. A skill name matches `^[a-z0-9][a-z0-9-]{0,63}$` and exists once in the repository.
