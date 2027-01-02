# Changelog

## [v0.20.1](https://github.com/ostendorf-cloud/windkraft/compare/v0.20.0...v0.20.1) (2027-01-02)

### Bug Fixes

- **app:** keep the keyboard focus when a save fails ([#653](https://github.com/ostendorf-cloud/windkraft/pull/653))
- **app:** repair the faults of a second walk through the app ([#651](https://github.com/ostendorf-cloud/windkraft/pull/651))
- **runner:** repair empty mise tool folders before a run ([#646](https://github.com/ostendorf-cloud/windkraft/pull/646))

## [v0.20.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.19.0...v0.20.0) (2027-01-02)

### Features

- **app:** group the menu and rebuild overview, open task and runners ([#628](https://github.com/ostendorf-cloud/windkraft/pull/628))

### Bug Fixes

- **deps:** update the ui library to 0.21.1 ([#642](https://github.com/ostendorf-cloud/windkraft/pull/642))
- **chart:** accept Unicode in legal operator values ([#641](https://github.com/ostendorf-cloud/windkraft/pull/641))
- **engine:** drop the older approval of a bypassed step ([#639](https://github.com/ostendorf-cloud/windkraft/pull/639))
- **app:** keep each query answer under the key it was asked for ([#638](https://github.com/ostendorf-cloud/windkraft/pull/638))

## [v0.19.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.18.1...v0.19.0) (2027-01-01)

### Features

- **rentals:** rent a Hetzner server as a runner for some hours ([#629](https://github.com/ostendorf-cloud/windkraft/pull/629))
- **landing:** add an imprint and a privacy page ([#623](https://github.com/ostendorf-cloud/windkraft/pull/623))
- **runners:** name a missing agent program and offer to install it ([#626](https://github.com/ostendorf-cloud/windkraft/pull/626))
- **app:** center pages and separate account preferences from settings ([#616](https://github.com/ostendorf-cloud/windkraft/pull/616))
- **workflow:** let runners publish reviewed custom workflows ([#620](https://github.com/ostendorf-cloud/windkraft/pull/620))
- **charts:** share site templates and merge resource metadata ([#619](https://github.com/ostendorf-cloud/windkraft/pull/619))

### Bug Fixes

- **app:** keep each release list to its own answers ([#632](https://github.com/ostendorf-cloud/windkraft/pull/632))
- **incoming:** share the GitHub App client and limit unconfirmed access ([#630](https://github.com/ostendorf-cloud/windkraft/pull/630))
- **app:** keep saved limits when a number is unreadable ([#627](https://github.com/ostendorf-cloud/windkraft/pull/627))
- **workflow:** split tasks that belong in one other repository ([#622](https://github.com/ostendorf-cloud/windkraft/pull/622))
- **httpserver:** require concrete handlers for every API operation ([#607](https://github.com/ostendorf-cloud/windkraft/pull/607))
- **runner:** require complete job lists and cut errors at characters ([#610](https://github.com/ostendorf-cloud/windkraft/pull/610))
- **hosts:** sync and verify plugins during Update ([#602](https://github.com/ostendorf-cloud/windkraft/pull/602))
- **runner:** preserve reviewed commit messages on prepared rebases ([#613](https://github.com/ostendorf-cloud/windkraft/pull/613))
- **web:** match project and release filters to their requests ([#617](https://github.com/ostendorf-cloud/windkraft/pull/617))
- **landing:** start the usage picture at the cards ([#615](https://github.com/ostendorf-cloud/windkraft/pull/615))
- **cli:** follow cursors through empty pages ([#612](https://github.com/ostendorf-cloud/windkraft/pull/612))
- **providers:** refuse names that earlier records still use ([#609](https://github.com/ostendorf-cloud/windkraft/pull/609))
- keep task pictures for Open PR and recreate them after a runner move ([#606](https://github.com/ostendorf-cloud/windkraft/pull/606))
- **server:** add request IDs to domain logs and name invalid fields ([#605](https://github.com/ostendorf-cloud/windkraft/pull/605))
- **chart:** pass API environment and volumes to the migration Job ([#603](https://github.com/ostendorf-cloud/windkraft/pull/603))
- **landing:** use grayscale text smoothing for screenshots ([#598](https://github.com/ostendorf-cloud/windkraft/pull/598))
- **web:** check translated API labels and task usage ([#596](https://github.com/ostendorf-cloud/windkraft/pull/596))
- **checks:** use Podman by default for SEO and prefer explicit COMPOSE="docker compose" over deprecated CONTAINER, which still works with a warning until at least the next minor version after the warning first ships ([#594](https://github.com/ostendorf-cloud/windkraft/pull/594))
- **runner:** scope Git hooks to the task repository ([#591](https://github.com/ostendorf-cloud/windkraft/pull/591))
- show server and site versions in footers ([#589](https://github.com/ostendorf-cloud/windkraft/pull/589))

## [v0.18.1](https://github.com/ostendorf-cloud/windkraft/compare/v0.18.0...v0.18.1) (2026-12-30)

### Bug Fixes

- **scheduler:** count the Claude quota of Antigravity on its own ([#587](https://github.com/ostendorf-cloud/windkraft/pull/587))

## [v0.18.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.17.0...v0.18.0) (2026-12-30)

### Features

- **runner:** publish reviewed work without a model ([#586](https://github.com/ostendorf-cloud/windkraft/pull/586))
- limit command output and weighted token usage ([#583](https://github.com/ostendorf-cloud/windkraft/pull/583))
- **usage:** show completion costs and what agents read ([#581](https://github.com/ostendorf-cloud/windkraft/pull/581))

### Bug Fixes

- **engine:** name task branches before push-enabled work ([#585](https://github.com/ostendorf-cloud/windkraft/pull/585))
- **app:** fit runner assignment and clarify budget blocks ([#582](https://github.com/ostendorf-cloud/windkraft/pull/582))
- stabilize runner and browser checks ([#578](https://github.com/ostendorf-cloud/windkraft/pull/578))

### Performance

- **brief:** budget task run context and shorten workflows ([#579](https://github.com/ostendorf-cloud/windkraft/pull/579))

## [v0.17.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.16.0...v0.17.0) (2026-12-29)

### Breaking Changes

- **runner:** recover a lost push only at its confirmed commit ([#556](https://github.com/ostendorf-cloud/windkraft/pull/556))

### Features

- **engine:** check for conflicts before review ([#574](https://github.com/ostendorf-cloud/windkraft/pull/574))
- **landing:** show public Windkraft merge activity ([#573](https://github.com/ostendorf-cloud/windkraft/pull/573))
- use Windkraft spelling and keep dev tools off landing page ([#567](https://github.com/ostendorf-cloud/windkraft/pull/567))

### Bug Fixes

- **runner:** install ripgrep and jq on hosts and in the image ([#576](https://github.com/ostendorf-cloud/windkraft/pull/576))
- **app:** prevent stale task edits and restore navigation ([#575](https://github.com/ostendorf-cloud/windkraft/pull/575))
- **engine:** recheck the selected login before starting a run ([#562](https://github.com/ostendorf-cloud/windkraft/pull/562))
- **docs:** keep navigation in the language of the article ([#557](https://github.com/ostendorf-cloud/windkraft/pull/557))
- **runner:** load convention plugins in Codex and Antigravity runs ([#560](https://github.com/ostendorf-cloud/windkraft/pull/560))
- **cli:** disable terminal echo before prompting for a token ([#555](https://github.com/ostendorf-cloud/windkraft/pull/555))
- **runner:** accept pull requests after a repository rename ([#554](https://github.com/ostendorf-cloud/windkraft/pull/554))
- **landing:** preserve hydration markers for empty links ([#553](https://github.com/ostendorf-cloud/windkraft/pull/553))
- **runner:** keep Playwright browsers used by other runs ([#551](https://github.com/ostendorf-cloud/windkraft/pull/551))

## [v0.16.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.15.0...v0.16.0) (2026-12-28)

### Features

- **auth:** limit personal tokens to reads or task creation ([#550](https://github.com/ostendorf-cloud/windkraft/pull/550))

### Bug Fixes

- **scheduler:** end a limit pause when quota returns early ([#549](https://github.com/ostendorf-cloud/windkraft/pull/549))
- **landing:** place documentation beside the product name ([#547](https://github.com/ostendorf-cloud/windkraft/pull/547))

## [v0.15.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.14.0...v0.15.0) (2026-12-28)

### Features

- **runner:** show whether a runner runs on WSL, Kubernetes or Linux ([#540](https://github.com/ostendorf-cloud/windkraft/pull/540))

### Bug Fixes

- **runner:** preserve Codex logins during concurrent runs ([#546](https://github.com/ostendorf-cloud/windkraft/pull/546))
- **app:** rewrite German activity, usage and orchestrator texts ([#545](https://github.com/ostendorf-cloud/windkraft/pull/545))
- **app:** name the Take off button by its visible words ([#544](https://github.com/ostendorf-cloud/windkraft/pull/544))
- **app:** let the keyboard read every command, code block and table ([#543](https://github.com/ostendorf-cloud/windkraft/pull/543))
- **app:** wrap the webhook secret row on a phone ([#542](https://github.com/ostendorf-cloud/windkraft/pull/542))
- **app:** rewrite German settings, runner, host and workflow texts ([#538](https://github.com/ostendorf-cloud/windkraft/pull/538))
- **hosts:** update the plugins of a host every hour ([#539](https://github.com/ostendorf-cloud/windkraft/pull/539))

## [v0.14.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.13.0...v0.14.0) (2026-12-26)

### Breaking Changes

- **incoming:** give a source to the person who adds it ([#536](https://github.com/ostendorf-cloud/windkraft/pull/536))

### Features

- **app:** split the settings into tabs ([#535](https://github.com/ostendorf-cloud/windkraft/pull/535))

### Bug Fixes

- **runner:** limit the build caches and refuse a nearly full disk ([#537](https://github.com/ostendorf-cloud/windkraft/pull/537))
- **workflow:** keep a requested draft and wait for it at the merge ([#533](https://github.com/ostendorf-cloud/windkraft/pull/533))

## [v0.13.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.12.0...v0.13.0) (2026-12-26)

### Features

- **usage:** show sessions outside windkraft ([#522](https://github.com/ostendorf-cloud/windkraft/pull/522))

### Bug Fixes

- **app:** rewrite the German texts of tasks, sessions, releases and chat ([#530](https://github.com/ostendorf-cloud/windkraft/pull/530))
- **app:** name the agent program in the sign-in help ([#528](https://github.com/ostendorf-cloud/windkraft/pull/528))
- **app:** unify German terms and rewrite the texts of the main pages ([#526](https://github.com/ostendorf-cloud/windkraft/pull/526))
- **landing:** write the German text again ([#523](https://github.com/ostendorf-cloud/windkraft/pull/523))
- **push:** sign the VAPID subject with a single mailto: prefix ([#520](https://github.com/ostendorf-cloud/windkraft/pull/520))

## [v0.12.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.11.0...v0.12.0) (2026-12-25)

### Features

- **orchestrator:** steer projects and pause runners ([#519](https://github.com/ostendorf-cloud/windkraft/pull/519))
- **usage:** show the cache share, its saving and the cost by kind ([#515](https://github.com/ostendorf-cloud/windkraft/pull/515))
- **engine:** move a waiting task off a full runner ([#518](https://github.com/ostendorf-cloud/windkraft/pull/518))
- record the brief size, plugins and used skills of every run ([#505](https://github.com/ostendorf-cloud/windkraft/pull/505))
- answer a multiple question with none of its options ([#517](https://github.com/ostendorf-cloud/windkraft/pull/517))
- **orchestrator:** add several rules at once and export them ([#516](https://github.com/ostendorf-cloud/windkraft/pull/516))
- record the changed lines of each merged pull request ([#496](https://github.com/ostendorf-cloud/windkraft/pull/496))
- **landing:** show several runners, the usage and what else is new ([#502](https://github.com/ostendorf-cloud/windkraft/pull/502))
- **orchestrator:** start tasks from the backlog that others filed ([#507](https://github.com/ostendorf-cloud/windkraft/pull/507))
- **usage:** estimate the cost of runs whose agent reports none ([#504](https://github.com/ostendorf-cloud/windkraft/pull/504))
- **app:** show every list item in one row ([#501](https://github.com/ostendorf-cloud/windkraft/pull/501))
- **workflow:** compile the code after the rebase of Open PR ([#500](https://github.com/ostendorf-cloud/windkraft/pull/500))
- **app:** show loading, empty and error states in one form ([#477](https://github.com/ostendorf-cloud/windkraft/pull/477))
- optional hours in which a runner takes work ([#442](https://github.com/ostendorf-cloud/windkraft/pull/442))
- **cli:** read the usage over time and the usage of a task ([#480](https://github.com/ostendorf-cloud/windkraft/pull/480))
- **usage:** count waits for a person and add rework metrics ([#478](https://github.com/ostendorf-cloud/windkraft/pull/478))
- **app:** make the top line a quiet row, on a phone part of the header ([#479](https://github.com/ostendorf-cloud/windkraft/pull/479))
- **hosts:** report that closed local ports can hang in WSL ([#475](https://github.com/ostendorf-cloud/windkraft/pull/475))
- index decision records and concept of project repositories ([#457](https://github.com/ostendorf-cloud/windkraft/pull/457))
- **api:** name the web address of a task in web_url ([#470](https://github.com/ostendorf-cloud/windkraft/pull/470))
- **server:** report a runner that stays disconnected ([#468](https://github.com/ostendorf-cloud/windkraft/pull/468))

### Bug Fixes

- **server:** count no visit for a return that changed nothing ([#511](https://github.com/ostendorf-cloud/windkraft/pull/511))
- **runner:** end a run whose agent waits for a hanging command ([#514](https://github.com/ostendorf-cloud/windkraft/pull/514))
- **engine:** keep the work on a runner a waiting task moves off ([#509](https://github.com/ostendorf-cloud/windkraft/pull/509))
- stop the release and the signature check when a lookup is unclear ([#513](https://github.com/ostendorf-cloud/windkraft/pull/513))
- **api:** log a request the client gave up as 499, not as an error ([#508](https://github.com/ostendorf-cloud/windkraft/pull/508))
- **hosts:** connect the runner after an update, check it as the service ([#503](https://github.com/ostendorf-cloud/windkraft/pull/503))
- **server:** keep the read token while the runner is paused ([#506](https://github.com/ostendorf-cloud/windkraft/pull/506))
- **server:** count a waiting task from the start of its wait ([#491](https://github.com/ostendorf-cloud/windkraft/pull/491))
- **runner:** let a start wait for the cleanup of its task ([#498](https://github.com/ostendorf-cloud/windkraft/pull/498))
- **skills:** name --comments for tasks show in the windkraft skill ([#497](https://github.com/ostendorf-cloud/windkraft/pull/497))
- **engine:** stop retrying a start frame that is too large ([#493](https://github.com/ostendorf-cloud/windkraft/pull/493))
- **cli:** exit with 2 on wrong arguments, find names in any case ([#494](https://github.com/ostendorf-cloud/windkraft/pull/494))
- **runner:** report in runner check the settings that runner run refuses ([#481](https://github.com/ostendorf-cloud/windkraft/pull/481))
- **runner:** refuse a server address with ws or wss ([#481](https://github.com/ostendorf-cloud/windkraft/pull/481))
- **runner:** pass no runner setting on from runner check ([#481](https://github.com/ostendorf-cloud/windkraft/pull/481))
- **runnerhub:** keep the workspace of a task that came back ([#488](https://github.com/ostendorf-cloud/windkraft/pull/488))
- **release:** keep latest and formulas on the highest release ([#487](https://github.com/ostendorf-cloud/windkraft/pull/487))
- remove a provider account completely or not at all ([#483](https://github.com/ostendorf-cloud/windkraft/pull/483))
- **engine:** keep a refused task on a runner without read access ([#453](https://github.com/ostendorf-cloud/windkraft/pull/453))
- **api:** refuse unknown nested fields and the NUL character ([#476](https://github.com/ostendorf-cloud/windkraft/pull/476))
- **runner:** report a broken agy and drop the unused terminal mode ([#473](https://github.com/ostendorf-cloud/windkraft/pull/473))
- **hosts:** reconnect after silence and never leave a host blocked ([#474](https://github.com/ostendorf-cloud/windkraft/pull/474))
- **app:** say why the server refused an action ([#471](https://github.com/ostendorf-cloud/windkraft/pull/471))
- **runner:** send a task back for a blocking code scanning alert ([#452](https://github.com/ostendorf-cloud/windkraft/pull/452))
- **engine:** store the push of a stopped run before the run ends ([#465](https://github.com/ostendorf-cloud/windkraft/pull/465))

## [v0.11.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.10.0...v0.11.0) (2026-12-25)

### Breaking Changes

- **hosts:** remove the connection to a host over SSH ([#461](https://github.com/ostendorf-cloud/windkraft/pull/461))
- **runner:** fail a run when an enabled plugin is not loaded ([#408](https://github.com/ostendorf-cloud/windkraft/pull/408))

### Features

- **orchestrator:** park and start tasks with its token ([#463](https://github.com/ostendorf-cloud/windkraft/pull/463))
- **usage:** review the usage and propose what to cut ([#459](https://github.com/ostendorf-cloud/windkraft/pull/459))
- **release:** compare published versions with the Git tags ([#435](https://github.com/ostendorf-cloud/windkraft/pull/435))
- show the handover record of a task in the API and the web app ([#423](https://github.com/ostendorf-cloud/windkraft/pull/423))
- **workflow:** report each check by name in the implement step ([#446](https://github.com/ostendorf-cloud/windkraft/pull/446))
- announce a release that is ready or stuck ([#419](https://github.com/ostendorf-cloud/windkraft/pull/419))
- **server:** export the metrics over OTLP ([#439](https://github.com/ostendorf-cloud/windkraft/pull/439))
- read usage, budgets and scheduler state with CLI and MCP ([#427](https://github.com/ostendorf-cloud/windkraft/pull/427))
- **runner:** install archive tools on hosts and in the image ([#418](https://github.com/ostendorf-cloud/windkraft/pull/418))
- **activity:** show what the orchestrator does and costs ([#415](https://github.com/ostendorf-cloud/windkraft/pull/415))
- **runner:** name failing tests and base history of red checks ([#412](https://github.com/ostendorf-cloud/windkraft/pull/412))
- **cli:** add contexts with a config file and token files ([#403](https://github.com/ostendorf-cloud/windkraft/pull/403))

### Bug Fixes

- **usage:** keep the tokens of a run that names no model ([#462](https://github.com/ostendorf-cloud/windkraft/pull/462))
- **engine:** hold unsent checks while the scheduler is paused ([#464](https://github.com/ostendorf-cloud/windkraft/pull/464))
- **engine:** refuse changes_requested without a return reason ([#458](https://github.com/ostendorf-cloud/windkraft/pull/458))
- **engine:** check pause, runners and provider again at each start ([#440](https://github.com/ostendorf-cloud/windkraft/pull/440))
- **auth:** keep API tokens off approvals and push routes ([#456](https://github.com/ostendorf-cloud/windkraft/pull/456))
- **runner:** repeat a transient GitHub error in the merge check ([#455](https://github.com/ostendorf-cloud/windkraft/pull/455))
- **server:** treat faults of opinions and turns as those of tasks ([#454](https://github.com/ostendorf-cloud/windkraft/pull/454))
- **runner:** keep the pnpm store out of the clone of a task ([#441](https://github.com/ostendorf-cloud/windkraft/pull/441))
- **incoming:** recover after a reinstall and keep a source's repository ([#451](https://github.com/ostendorf-cloud/windkraft/pull/451))
- **hosts:** let the plugin list move every plugin it names ([#449](https://github.com/ostendorf-cloud/windkraft/pull/449))
- **engine:** stop workflows that go in a circle without waiting ([#450](https://github.com/ostendorf-cloud/windkraft/pull/450))
- **server:** end live updates and terminals with the sign-in ([#448](https://github.com/ostendorf-cloud/windkraft/pull/448))
- **db:** roll back a transaction when its function panics ([#443](https://github.com/ostendorf-cloud/windkraft/pull/443))
- **runner:** show the temporary folder of a run as /tmp in its box ([#445](https://github.com/ostendorf-cloud/windkraft/pull/445))
- **runner:** finish a task whose pull request merged during the rebase ([#444](https://github.com/ostendorf-cloud/windkraft/pull/444))
- **runner:** check the sign-in of an agent in its box ([#438](https://github.com/ostendorf-cloud/windkraft/pull/438))
- **runner:** keep a failed mise install from stopping the whole runner ([#437](https://github.com/ostendorf-cloud/windkraft/pull/437))
- keep host replies and find runs after page 100 ([#433](https://github.com/ostendorf-cloud/windkraft/pull/433))
- stop lost settings, doubled terminal output and endless sign-ins ([#432](https://github.com/ostendorf-cloud/windkraft/pull/432))
- **engine:** skip unsent runs, read whole lists, refuse a pool of one ([#431](https://github.com/ostendorf-cloud/windkraft/pull/431))
- **skills:** set a dependency when an approval says a task waits ([#429](https://github.com/ostendorf-cloud/windkraft/pull/429))
- **workflow:** follow the dependency gate in the security step ([#426](https://github.com/ostendorf-cloud/windkraft/pull/426))
- **runner:** say when the signing socket path is too long ([#424](https://github.com/ostendorf-cloud/windkraft/pull/424))
- **engine:** decide a timeout or loss from the state under the lock ([#406](https://github.com/ostendorf-cloud/windkraft/pull/406))
- **runner:** handle unreadable recordings and forget finished turns ([#421](https://github.com/ostendorf-cloud/windkraft/pull/421))
- **runner:** run the git hooks of a repository in the clone of a task ([#417](https://github.com/ostendorf-cloud/windkraft/pull/417))
- **workflow:** check for conflicts right before Implement ends ([#414](https://github.com/ostendorf-cloud/windkraft/pull/414))
- **engine:** bind a push or merge to the run or check that asks ([#413](https://github.com/ostendorf-cloud/windkraft/pull/413))
- **runner:** read every page of the checks before CI counts as green ([#411](https://github.com/ostendorf-cloud/windkraft/pull/411))
- **runner:** apply every result check to a recovered run too ([#407](https://github.com/ostendorf-cloud/windkraft/pull/407))
- **workflow:** read the schema rules before planning a table ([#405](https://github.com/ostendorf-cloud/windkraft/pull/405))
- **hosts:** wait for the restarted runner during an update ([#404](https://github.com/ostendorf-cloud/windkraft/pull/404))
- **runner:** copy the new Antigravity login files into the box ([#401](https://github.com/ostendorf-cloud/windkraft/pull/401))
- **hosts:** print PowerShell commands that keep WSL running ([#402](https://github.com/ostendorf-cloud/windkraft/pull/402))
- check a runner's repository list for opinion rounds ([#396](https://github.com/ostendorf-cloud/windkraft/pull/396))

## [v0.10.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.9.0...v0.10.0) (2026-12-24)

### Breaking Changes

- turn chats into concept tasks and remove initiatives ([#390](https://github.com/ostendorf-cloud/windkraft/pull/390))
- **orchestrator:** one conversation with a built-in orchestrator ([#385](https://github.com/ostendorf-cloud/windkraft/pull/385))
- **runner:** move a task on from its pushed branch with a runner lease ([#132](https://github.com/ostendorf-cloud/windkraft/pull/132))
- cut the inbox by who acts next ([#357](https://github.com/ostendorf-cloud/windkraft/pull/357))
- **runner:** run agents in a box away from the runner's logins ([#285](https://github.com/ostendorf-cloud/windkraft/pull/285))
- **hosts:** add a host with one command, without SSH ([#308](https://github.com/ostendorf-cloud/windkraft/pull/308))

### Features

- **orchestrator:** discuss a task with several models from the chat ([#387](https://github.com/ostendorf-cloud/windkraft/pull/387))
- **orchestrator:** let a session outside wait for events and answer ([#388](https://github.com/ostendorf-cloud/windkraft/pull/388))
- **opinions:** ask several models before a concept is approved ([#383](https://github.com/ostendorf-cloud/windkraft/pull/383))
- **orchestrator:** show item levels to the built-in turn ([#386](https://github.com/ostendorf-cloud/windkraft/pull/386))
- **orchestrator:** ask several models within its authority ([#384](https://github.com/ostendorf-cloud/windkraft/pull/384))
- let the orchestrator set how urgent an item is ([#381](https://github.com/ostendorf-cloud/windkraft/pull/381))
- hold items and hand them over when the orchestrator is silent ([#378](https://github.com/ostendorf-cloud/windkraft/pull/378))
- **inbox:** keep a caught secret in "Needs you" until it is closed ([#312](https://github.com/ostendorf-cloud/windkraft/pull/312))
- **opinions:** wait for a paused runner that can run a model ([#380](https://github.com/ostendorf-cloud/windkraft/pull/380))
- ask several models for their view on a task ([#317](https://github.com/ostendorf-cloud/windkraft/pull/317))
- **projects:** order projects in priority groups ([#333](https://github.com/ostendorf-cloud/windkraft/pull/333))
- color limits by pace and show the provider logos ([#376](https://github.com/ostendorf-cloud/windkraft/pull/376))
- chart what is left of the weekly and five hour limit ([#335](https://github.com/ostendorf-cloud/windkraft/pull/335))
- **runners:** pause a runner before its machine is switched off ([#339](https://github.com/ostendorf-cloud/windkraft/pull/339))
- hold merges while the default branch is red and file a repair task ([#314](https://github.com/ostendorf-cloud/windkraft/pull/314))
- let an orchestrator act under its own identity ([#323](https://github.com/ostendorf-cloud/windkraft/pull/323))
- give runners a priority so a strong machine gets a task first ([#324](https://github.com/ostendorf-cloud/windkraft/pull/324))
- **hosts:** try each agent program at the end of setup and update ([#325](https://github.com/ostendorf-cloud/windkraft/pull/325))
- show returns, rounds and failures of work ([#288](https://github.com/ostendorf-cloud/windkraft/pull/288))
- **releases:** show the releases of all projects first ([#321](https://github.com/ostendorf-cloud/windkraft/pull/321))
- **runner:** detect the usage limit of Codex and prove it on Linux ([#311](https://github.com/ostendorf-cloud/windkraft/pull/311))
- **runner:** add check --run, a smoke run of the agent programs ([#310](https://github.com/ostendorf-cloud/windkraft/pull/310))
- rename a provider account with its usage, budgets and runners ([#309](https://github.com/ostendorf-cloud/windkraft/pull/309))
- **notify:** push by urgency, with quiet hours and answers on the phone ([#305](https://github.com/ostendorf-cloud/windkraft/pull/305))
- **task:** add concept tasks that only a person can approve ([#304](https://github.com/ostendorf-cloud/windkraft/pull/304))
- **incoming:** tasks come in from Linear and GitHub issues ([#124](https://github.com/ostendorf-cloud/windkraft/pull/124))
- create tasks in other projects and split a task in Plan ([#109](https://github.com/ostendorf-cloud/windkraft/pull/109))
- use several Claude Code and Codex accounts on one runner ([#287](https://github.com/ostendorf-cloud/windkraft/pull/287))
- count repeated reports and close duplicates at triage ([#286](https://github.com/ostendorf-cloud/windkraft/pull/286))
- tell the admin what an upgrade needs ([#284](https://github.com/ostendorf-cloud/windkraft/pull/284))
- show what holds the work up ([#283](https://github.com/ostendorf-cloud/windkraft/pull/283))
- let Implement prove a CI-only check on a draft pull request ([#281](https://github.com/ostendorf-cloud/windkraft/pull/281))
- **runner:** name all failed merge queue jobs with their runs ([#279](https://github.com/ostendorf-cloud/windkraft/pull/279))
- **workflow:** attach the pictures of a plan to the pull request ([#276](https://github.com/ostendorf-cloud/windkraft/pull/276))
- **brief:** tell a rerun that its earlier run was cut off ([#277](https://github.com/ostendorf-cloud/windkraft/pull/277))
- ship the skills windkraft and orchestrator as a plugin ([#270](https://github.com/ostendorf-cloud/windkraft/pull/270))
- **app:** show runners as cards with programs, accounts and load ([#269](https://github.com/ostendorf-cloud/windkraft/pull/269))

### Bug Fixes

- **task:** approve only the version of a text that was seen ([#391](https://github.com/ostendorf-cloud/windkraft/pull/391))
- **provideraccounts:** rename the account in the orchestrator runs ([#389](https://github.com/ostendorf-cloud/windkraft/pull/389))
- **engine:** count no visit for a return after the rebase of open PR ([#371](https://github.com/ostendorf-cloud/windkraft/pull/371))
- **runner:** wait for the required checks of the base branch ([#366](https://github.com/ostendorf-cloud/windkraft/pull/366))
- **runner:** count no visit for a queue removal for a merge conflict ([#364](https://github.com/ostendorf-cloud/windkraft/pull/364))
- **engine:** read conversation input without the wall clock ([#365](https://github.com/ostendorf-cloud/windkraft/pull/365))
- **engine:** send no notification when a lost runner returns ([#363](https://github.com/ostendorf-cloud/windkraft/pull/363))
- **web:** read the runner metrics after the runner list ([#362](https://github.com/ostendorf-cloud/windkraft/pull/362))
- **hosts:** install mise and gh from their GitHub releases ([#361](https://github.com/ostendorf-cloud/windkraft/pull/361))
- **hosts:** find the last operation of a host without the clock ([#353](https://github.com/ostendorf-cloud/windkraft/pull/353))
- **engine:** count no visit for a return for a merge conflict ([#313](https://github.com/ostendorf-cloud/windkraft/pull/313))
- **workflow:** rebase once in a run before the final checks ([#356](https://github.com/ostendorf-cloud/windkraft/pull/356))
- **hosts:** install mise 2026.12.16 ([#351](https://github.com/ostendorf-cloud/windkraft/pull/351))
- **engine:** find the newest run without the wall clock ([#349](https://github.com/ostendorf-cloud/windkraft/pull/349))
- give each reason one meaning for every token ([#348](https://github.com/ostendorf-cloud/windkraft/pull/348))
- **db:** apply a migration with a lower version than the database has ([#347](https://github.com/ostendorf-cloud/windkraft/pull/347))
- **notify:** find the last delivery of a webhook without the clock ([#345](https://github.com/ostendorf-cloud/windkraft/pull/345))
- order the cut-off note and open stays without the wall clock ([#344](https://github.com/ostendorf-cloud/windkraft/pull/344))
- **app:** show changes made while the event stream opens ([#341](https://github.com/ostendorf-cloud/windkraft/pull/341))
- **runner:** warn that Codex is signed out only when it is ([#340](https://github.com/ostendorf-cloud/windkraft/pull/340))
- **engine:** order runs and comments without the wall clock ([#334](https://github.com/ostendorf-cloud/windkraft/pull/334))
- **runner:** report the Codex sign-in by the key a run uses ([#336](https://github.com/ostendorf-cloud/windkraft/pull/336))
- **api:** accept the cursor of a list after a long name ([#332](https://github.com/ostendorf-cloud/windkraft/pull/332))
- **hosts:** leave the clock of a WSL 2 host to WSL ([#329](https://github.com/ostendorf-cloud/windkraft/pull/329))
- **history:** keep the slot history in order when the clock steps back ([#322](https://github.com/ostendorf-cloud/windkraft/pull/322))
- accept U+FFFD in the name of a list cursor ([#318](https://github.com/ostendorf-cloud/windkraft/pull/318))
- say in the brief why a task came back to a step ([#316](https://github.com/ostendorf-cloud/windkraft/pull/316))
- **hosts:** say cannot connect when a host does not answer ([#307](https://github.com/ostendorf-cloud/windkraft/pull/307))
- **runner:** report a pushed tip for a run recovered after a restart ([#306](https://github.com/ostendorf-cloud/windkraft/pull/306))
- **workflow:** plan a temporary change for a failing test as code ([#300](https://github.com/ostendorf-cloud/windkraft/pull/300))
- keep the limits of a task when a result replaces its description ([#303](https://github.com/ostendorf-cloud/windkraft/pull/303))
- **hosts:** say what each account gave when the SSH logins stay open ([#302](https://github.com/ostendorf-cloud/windkraft/pull/302))
- refuse a plan without a branch name ([#301](https://github.com/ostendorf-cloud/windkraft/pull/301))
- accept a repeat whose change an earlier run already pushed ([#295](https://github.com/ostendorf-cloud/windkraft/pull/295))
- **workflow:** cite only tasks that already have a number ([#298](https://github.com/ostendorf-cloud/windkraft/pull/298))
- **app:** keep the labels of the graphs readable at phone width ([#299](https://github.com/ostendorf-cloud/windkraft/pull/299))
- **brief:** keep older results whole within a size budget ([#292](https://github.com/ostendorf-cloud/windkraft/pull/292))
- verify Claude Code 2.1.354 and hold it on hosts ([#296](https://github.com/ostendorf-cloud/windkraft/pull/296))
- **workflow:** check a commit subject before it is used ([#294](https://github.com/ostendorf-cloud/windkraft/pull/294))
- **scripts:** record the exit code of a program that ends late ([#293](https://github.com/ostendorf-cloud/windkraft/pull/293))
- refuse a result comment that says nothing ([#290](https://github.com/ostendorf-cloud/windkraft/pull/290))
- **runner:** sync a re-created worktree with the remote branch ([#291](https://github.com/ostendorf-cloud/windkraft/pull/291))
- **brief:** pass earlier results whole ([#113](https://github.com/ostendorf-cloud/windkraft/pull/113))
- **workflow:** tell the plan step to rebase, never merge ([#282](https://github.com/ostendorf-cloud/windkraft/pull/282))
- **runner:** move an empty branch that is on the remote ([#275](https://github.com/ostendorf-cloud/windkraft/pull/275))
- look up a task by its number with one request ([#271](https://github.com/ostendorf-cloud/windkraft/pull/271))

## [v0.9.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.8.0...v0.9.0) (2026-12-22)

### Breaking Changes

- **runner:** keep secrets from agents, output and pushes ([#203](https://github.com/ostendorf-cloud/windkraft/pull/203))
- ship the workflows and their instructions with the release ([#209](https://github.com/ostendorf-cloud/windkraft/pull/209))
- count usage and budgets for the account of the run ([#227](https://github.com/ostendorf-cloud/windkraft/pull/227))

### Features

- give an instance a label and a color ([#268](https://github.com/ostendorf-cloud/windkraft/pull/268))
- **hosts:** store the GitHub login once and send it to the hosts ([#263](https://github.com/ostendorf-cloud/windkraft/pull/263))
- search tasks by number, title and description ([#253](https://github.com/ostendorf-cloud/windkraft/pull/253))
- show agents the other open tasks and likely duplicates ([#112](https://github.com/ostendorf-cloud/windkraft/pull/112))
- **chart:** switch Claude Code off in the runner chart ([#248](https://github.com/ostendorf-cloud/windkraft/pull/248))
- show answered questions in full in the brief ([#247](https://github.com/ostendorf-cloud/windkraft/pull/247))
- choose accounts and sign in on the card of a host ([#260](https://github.com/ostendorf-cloud/windkraft/pull/260))
- edit own workflows and pin tasks to a workflow revision ([#261](https://github.com/ostendorf-cloud/windkraft/pull/261))
- **engine:** put the task's web address into the brief ([#250](https://github.com/ostendorf-cloud/windkraft/pull/250))
- let tasks wait for other tasks and start them when those are done ([#234](https://github.com/ostendorf-cloud/windkraft/pull/234))
- **runner:** wait for the API limit of GitHub in checks ([#233](https://github.com/ostendorf-cloud/windkraft/pull/233))
- **sessions:** show the project of each session and filter by it ([#225](https://github.com/ostendorf-cloud/windkraft/pull/225))
- **hosts:** set up a host from its SSH access and harden it ([#224](https://github.com/ostendorf-cloud/windkraft/pull/224))
- show how many tasks are running ([#236](https://github.com/ostendorf-cloud/windkraft/pull/236))
- **runner:** stop giving work to a runner that cannot prepare a run ([#226](https://github.com/ostendorf-cloud/windkraft/pull/226))
- **runner:** give each run its own temporary folder on disk ([#230](https://github.com/ostendorf-cloud/windkraft/pull/230))
- **runner:** queue a merge again after an interrupted check ([#218](https://github.com/ostendorf-cloud/windkraft/pull/218))
- show run graphs and record why tasks wait ([#217](https://github.com/ostendorf-cloud/windkraft/pull/217))
- repeat failed checks once before a task goes back to Implement ([#192](https://github.com/ostendorf-cloud/windkraft/pull/192))
- plan tasks for a target release and show what is missing ([#214](https://github.com/ostendorf-cloud/windkraft/pull/214))
- **runner:** run a runner in Kubernetes, installed with a chart ([#188](https://github.com/ostendorf-cloud/windkraft/pull/188))
- **runners:** delete a runner ([#199](https://github.com/ostendorf-cloud/windkraft/pull/199))
- keep an approval when a branch only caught up with main ([#189](https://github.com/ostendorf-cloud/windkraft/pull/189))
- **hosts:** support Ubuntu 26.04 in the host setup ([#184](https://github.com/ostendorf-cloud/windkraft/pull/184))

### Bug Fixes

- continue tasks after their runner restarted ([#254](https://github.com/ostendorf-cloud/windkraft/pull/254))
- **hosts:** say "already done" only when a step applied nothing ([#266](https://github.com/ostendorf-cloud/windkraft/pull/266))
- **workflow:** leave checks the host cannot run to CI ([#255](https://github.com/ostendorf-cloud/windkraft/pull/255))
- **runner:** turn off the AI attribution of Claude Code in runs ([#265](https://github.com/ostendorf-cloud/windkraft/pull/265))
- **ci:** wait for the host network and the app start in the image check ([#264](https://github.com/ostendorf-cloud/windkraft/pull/264))
- **workflow:** never assume a person's reasons or motives ([#252](https://github.com/ostendorf-cloud/windkraft/pull/252))
- **hosts:** install uv so that mise can install PyPI tools ([#257](https://github.com/ostendorf-cloud/windkraft/pull/257))
- **hosts:** judge a commit ref of a plugin by its marketplace entry ([#251](https://github.com/ostendorf-cloud/windkraft/pull/251))
- **build:** give chart-docs and generate their own temporary folders ([#256](https://github.com/ostendorf-cloud/windkraft/pull/256))
- **workflow:** check before the review verdict that the branch merges ([#258](https://github.com/ostendorf-cloud/windkraft/pull/258))
- **runner:** install codex-code-mode-host beside codex ([#235](https://github.com/ostendorf-cloud/windkraft/pull/235))
- **brief:** escape marker runs of any length and cut after escaping ([#249](https://github.com/ostendorf-cloud/windkraft/pull/249))
- **runner:** keep the output of an agent that ends quickly ([#211](https://github.com/ostendorf-cloud/windkraft/pull/211))
- **api:** sort board columns by priority across steps ([#246](https://github.com/ostendorf-cloud/windkraft/pull/246))
- **engine:** start nothing on a runner that stopped being ready ([#244](https://github.com/ostendorf-cloud/windkraft/pull/244))
- **app:** let the image check mock answer unmatched paths ([#242](https://github.com/ostendorf-cloud/windkraft/pull/242))
- **runner:** say what GitHub shows when a merge gives up ([#241](https://github.com/ostendorf-cloud/windkraft/pull/241))
- **runner:** name only the plugin install that a session loads ([#239](https://github.com/ostendorf-cloud/windkraft/pull/239))
- give runner hosts and the runner image the DejaVu fonts ([#238](https://github.com/ostendorf-cloud/windkraft/pull/238))
- **app:** keep open question forms inside 320 px ([#228](https://github.com/ostendorf-cloud/windkraft/pull/228))
- **runner:** wait for unfinished checks before a merge ([#223](https://github.com/ostendorf-cloud/windkraft/pull/223))
- build the sites of check:seo in copies of the apps ([#221](https://github.com/ostendorf-cloud/windkraft/pull/221))
- **runner:** keep agy from updating itself ([#222](https://github.com/ostendorf-cloud/windkraft/pull/222))
- **runner:** start an empty task branch from the default branch ([#219](https://github.com/ostendorf-cloud/windkraft/pull/219))
- **runner:** sign off the text before a merge queue takes it ([#204](https://github.com/ostendorf-cloud/windkraft/pull/204))
- **runner:** require the signing key of a runner in Kubernetes ([#220](https://github.com/ostendorf-cloud/windkraft/pull/220))
- **runner:** wait out a merge queue removal by the merge itself ([#213](https://github.com/ostendorf-cloud/windkraft/pull/213))
- **alert:** give every sender its own HTTP transport ([#210](https://github.com/ostendorf-cloud/windkraft/pull/210))
- **runner:** rebase on the runner before a merge so commits stay signed ([#206](https://github.com/ostendorf-cloud/windkraft/pull/206))
- **providers:** list a runner once under its account ([#183](https://github.com/ostendorf-cloud/windkraft/pull/183))
- **runner:** end program calls when a child keeps the output open ([#208](https://github.com/ostendorf-cloud/windkraft/pull/208))
- **docs:** allow OG images two minutes to render ([#191](https://github.com/ostendorf-cloud/windkraft/pull/191))
- **landing:** keep an install choice made before hydration ([#200](https://github.com/ostendorf-cloud/windkraft/pull/200))
- **cli:** give every client its own HTTP transport ([#196](https://github.com/ostendorf-cloud/windkraft/pull/196))
- **hosts:** write host files from the open input ([#185](https://github.com/ostendorf-cloud/windkraft/pull/185))
- **hosts:** read SSH addresses of GitHub over HTTPS on a set up host ([#194](https://github.com/ostendorf-cloud/windkraft/pull/194))
- **skills:** keep one pull request per task ([#190](https://github.com/ostendorf-cloud/windkraft/pull/190))

## [v0.8.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.7.1...v0.8.0) (2026-12-22)

### Features

- **cli:** run choices and the default in the command line and MCP ([#178](https://github.com/ostendorf-cloud/windkraft/pull/178))
- **runs:** a thinking level per run choice ([#177](https://github.com/ostendorf-cloud/windkraft/pull/177))
- **cli:** add the hosts group and read-only host MCP tools ([#176](https://github.com/ostendorf-cloud/windkraft/pull/176))
- **runs:** a step names provider, account and model, not a profile ([#174](https://github.com/ostendorf-cloud/windkraft/pull/174))
- **cli:** acknowledge finished tasks, retry an initiative turn ([#173](https://github.com/ostendorf-cloud/windkraft/pull/173))
- sort a message from one field into a task or a chat ([#162](https://github.com/ostendorf-cloud/windkraft/pull/162))
- **providers:** limits from recordings, accounts without five hours ([#171](https://github.com/ostendorf-cloud/windkraft/pull/171))
- **cli:** show and change runners from the terminal and MCP ([#170](https://github.com/ostendorf-cloud/windkraft/pull/170))
- **hosts:** repeat, update and remove a runner on a host ([#169](https://github.com/ostendorf-cloud/windkraft/pull/169))
- **providers:** Providers page, limits per account and a status line with them ([#168](https://github.com/ostendorf-cloud/windkraft/pull/168))
- name the branch of a task like a normal branch ([#167](https://github.com/ostendorf-cloud/windkraft/pull/167))
- **cli:** show, create and change projects from the terminal ([#166](https://github.com/ostendorf-cloud/windkraft/pull/166))
- **runner:** end all processes of a run, also outside its group ([#163](https://github.com/ostendorf-cloud/windkraft/pull/163))
- **engine:** move a waiting task off a gone runner by itself ([#164](https://github.com/ostendorf-cloud/windkraft/pull/164))
- **hosts:** set up a runner on a host over SSH ([#157](https://github.com/ostendorf-cloud/windkraft/pull/157))
- **runner:** run Antigravity headless with agy -p stream-json ([#161](https://github.com/ostendorf-cloud/windkraft/pull/161))
- **app:** rebuild the usage page with charts split by agent, model and account ([#158](https://github.com/ostendorf-cloud/windkraft/pull/158))
- **cli:** look at the runs of agents and stop one ([#156](https://github.com/ostendorf-cloud/windkraft/pull/156))
- **cli:** rebind a task to another runner from the command line and MCP ([#155](https://github.com/ostendorf-cloud/windkraft/pull/155))
- **release:** build a main build and load demo data ([#154](https://github.com/ostendorf-cloud/windkraft/pull/154))
- **engine:** say why a step runs again, refuse an unchanged branch ([#153](https://github.com/ostendorf-cloud/windkraft/pull/153))
- **runner:** run Codex headless and read its event stream ([#148](https://github.com/ostendorf-cloud/windkraft/pull/148))
- **runner:** merge through the merge queue or rebase and wait ([#150](https://github.com/ostendorf-cloud/windkraft/pull/150))
- **inbox:** split what needs the owner from what needs the operator ([#144](https://github.com/ostendorf-cloud/windkraft/pull/144))
- keep task numbers out of commit subjects and pull request titles ([#146](https://github.com/ostendorf-cloud/windkraft/pull/146))

### Bug Fixes

- **ci:** repeat the image-run browser load after a network change ([#175](https://github.com/ostendorf-cloud/windkraft/pull/175))
- **ci:** retry the download of the helm-unittest plugin ([#172](https://github.com/ostendorf-cloud/windkraft/pull/172))
- **runner:** count unpushed commits as a moved branch tip ([#159](https://github.com/ostendorf-cloud/windkraft/pull/159))
- **app:** keep long task titles inside their row ([#152](https://github.com/ostendorf-cloud/windkraft/pull/152))
- **runner:** know the trust dialogs of Claude Code since 2.1.353 ([#145](https://github.com/ostendorf-cloud/windkraft/pull/145))
- **runner:** keep the tests from ending the run around them ([#147](https://github.com/ostendorf-cloud/windkraft/pull/147))

## [v0.7.1](https://github.com/ostendorf-cloud/windkraft/compare/v0.7.0...v0.7.1) (2026-12-21)

### Bug Fixes

- **runner:** start Claude Code without --add-dir ([#142](https://github.com/ostendorf-cloud/windkraft/pull/142))

## [v0.7.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.6.0...v0.7.0) (2026-12-21)

### Features

- **initiative:** talk the idea through in short turns ([#130](https://github.com/ostendorf-cloud/windkraft/pull/130))
- sign in to agent programs from the runners page ([#139](https://github.com/ostendorf-cloud/windkraft/pull/139))

### Bug Fixes

- **runner:** answer the add directory dialog of Claude Code ([#141](https://github.com/ostendorf-cloud/windkraft/pull/141))

## [v0.6.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.5.0...v0.6.0) (2026-12-21)

### Breaking Changes

- several AI providers as accounts with eligibility and failover ([#119](https://github.com/ostendorf-cloud/windkraft/pull/119))

### Features

- **cli:** steer initiatives and serve an MCP server over stdio ([#137](https://github.com/ostendorf-cloud/windkraft/pull/137))
- **app:** overview page with status line (#626) ([#131](https://github.com/ostendorf-cloud/windkraft/pull/131))
- **providers:** serve public projects by default ([#135](https://github.com/ostendorf-cloud/windkraft/pull/135))
- take the rules of agent steps from a pinned skills repository ([#122](https://github.com/ostendorf-cloud/windkraft/pull/122))
- **hosts:** add hosts with SSH key, host key pin and system check (#607) ([#123](https://github.com/ostendorf-cloud/windkraft/pull/123))
- **app:** add a chat view per initiative ([#126](https://github.com/ostendorf-cloud/windkraft/pull/126))
- **notify:** notify through web push and a signed webhook per user ([#120](https://github.com/ostendorf-cloud/windkraft/pull/120))
- **usage:** usage per task, step and provider, with task limits and daily budgets (#595) ([#121](https://github.com/ostendorf-cloud/windkraft/pull/121))
- **runner:** refuse a run when a preflight check fails ([#118](https://github.com/ostendorf-cloud/windkraft/pull/118))
- **initiative:** add initiatives with versioned concepts (#584) ([#116](https://github.com/ostendorf-cloud/windkraft/pull/116))
- **usage:** usage report, metrics and budgets per account (#31) ([#105](https://github.com/ostendorf-cloud/windkraft/pull/105))

### Bug Fixes

- **engine:** name the rejected outcome and what the step takes ([#125](https://github.com/ostendorf-cloud/windkraft/pull/125))
- **runner:** tell the agent to use an outcome key of the step ([#127](https://github.com/ostendorf-cloud/windkraft/pull/127))
- **runner:** wait for every check of the head commit before ok and merge ([#134](https://github.com/ostendorf-cloud/windkraft/pull/134))
- **runners:** treat a capacity with 0 slots as off for the family ([#133](https://github.com/ostendorf-cloud/windkraft/pull/133))

## [v0.5.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.4.0...v0.5.0) (2026-12-20)

### Features

- **runner:** support the agents codex and opencode ([#108](https://github.com/ostendorf-cloud/windkraft/pull/108))

### Bug Fixes

- keep a run whose start was not seen and accept plain text options ([#114](https://github.com/ostendorf-cloud/windkraft/pull/114))
- **docs:** link the favicon below the base path ([#86](https://github.com/ostendorf-cloud/windkraft/pull/86))

## [v0.4.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.3.1...v0.4.0) (2026-12-20)

### Features

- **workflow:** add the built-in workflow Wait for merge ([#107](https://github.com/ostendorf-cloud/windkraft/pull/107))
- **cli:** change, park and start tasks from the terminal ([#104](https://github.com/ostendorf-cloud/windkraft/pull/104))
- decide yourself and a per-task ask level ([#101](https://github.com/ostendorf-cloud/windkraft/pull/101))
- domain metrics and an alarm webhook ([#103](https://github.com/ostendorf-cloud/windkraft/pull/103))
- **runner:** report CPU, RAM, disk and uptime of runners ([#99](https://github.com/ostendorf-cloud/windkraft/pull/99))
- **runner:** check that the plugins a repository enables are loaded ([#98](https://github.com/ostendorf-cloud/windkraft/pull/98))
- **cli:** steer a task from the terminal ([#96](https://github.com/ostendorf-cloud/windkraft/pull/96))

### Bug Fixes

- **runner:** read the checks through REST for a fine-grained token ([#106](https://github.com/ostendorf-cloud/windkraft/pull/106))
- **runner:** never hang at the start of Claude Code ([#102](https://github.com/ostendorf-cloud/windkraft/pull/102))
- **workflow:** rebase, not merge, and check commit subjects before push ([#100](https://github.com/ostendorf-cloud/windkraft/pull/100))

## [v0.3.1](https://github.com/ostendorf-cloud/windkraft/compare/v0.3.0...v0.3.1) (2026-12-20)

### Bug Fixes

- **runner:** take the remote branch when somebody else changed it ([#94](https://github.com/ostendorf-cloud/windkraft/pull/94))

## [v0.3.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.2.0...v0.3.0) (2026-12-20)

### Features

- **inbox:** list finished tasks in a section and mark them as seen ([#89](https://github.com/ostendorf-cloud/windkraft/pull/89))
- read-only access to all other repositories for agent steps ([#91](https://github.com/ostendorf-cloud/windkraft/pull/91))
- show the usage of runs through OpenTelemetry ([#84](https://github.com/ostendorf-cloud/windkraft/pull/84))
- read-only access to windkraft for agent runs ([#79](https://github.com/ostendorf-cloud/windkraft/pull/79))
- ask questions with single or multiple choice options ([#77](https://github.com/ostendorf-cloud/windkraft/pull/77))
- **app:** filter the task list by all states but canceled and done ([#80](https://github.com/ostendorf-cloud/windkraft/pull/80))

### Bug Fixes

- name the commit rules for the fix commits of the review step ([#92](https://github.com/ostendorf-cloud/windkraft/pull/92))
- **workflow:** send a branch that needs a rebase back to Implement ([#90](https://github.com/ostendorf-cloud/windkraft/pull/90))
- let a task branch be rewritten and name the priorities ([#87](https://github.com/ostendorf-cloud/windkraft/pull/87))
- **release:** write Command-line in the description of the formula ([#83](https://github.com/ostendorf-cloud/windkraft/pull/83))
- **app:** add the favicon ([#81](https://github.com/ostendorf-cloud/windkraft/pull/81))

## [v0.2.0](https://github.com/ostendorf-cloud/windkraft/compare/v0.1.1...v0.2.0) (2026-12-20)

### Features

- add API tokens and the command windkraft ([#76](https://github.com/ostendorf-cloud/windkraft/pull/76))

### Bug Fixes

- **runner:** name the new brief on resume, send a conflict back ([#78](https://github.com/ostendorf-cloud/windkraft/pull/78))
- **landing:** show the flag of the current language in the switch ([#73](https://github.com/ostendorf-cloud/windkraft/pull/73))

## [v0.1.1](https://github.com/ostendorf-cloud/windkraft/compare/v0.1.0...v0.1.1) (2026-12-19)

### Bug Fixes

- wait for the database at start ([#70](https://github.com/ostendorf-cloud/windkraft/pull/70))

## v0.1.0 (2026-12-19)

### Features

- **cli:** accept --version and version in every binary ([#68](https://github.com/ostendorf-cloud/windkraft/pull/68))
- **landing:** new look, install switch and comparison ([#52](https://github.com/ostendorf-cloud/windkraft/pull/52))
- **chart:** switch for the container hardening ([#42](https://github.com/ostendorf-cloud/windkraft/pull/42))
- search engine data for the sites and a check for it ([#37](https://github.com/ostendorf-cloud/windkraft/pull/37))
- choose the addresses of the sites when the container starts ([#35](https://github.com/ostendorf-cloud/windkraft/pull/35))
- set legal links and site links at run time ([#31](https://github.com/ostendorf-cloud/windkraft/pull/31))
- **web:** move language and colour mode into the settings and the account menu ([#28](https://github.com/ostendorf-cloud/windkraft/pull/28))
- **landing:** show language, colour mode and repository as icons in the header ([#30](https://github.com/ostendorf-cloud/windkraft/pull/30))
- **docs:** lead the root of the documentation to its first page ([#32](https://github.com/ostendorf-cloud/windkraft/pull/32))
- add the landing page with its image and chart component ([#25](https://github.com/ostendorf-cloud/windkraft/pull/25))
- **web:** add sessions, the read-only terminal and web push ([#21](https://github.com/ostendorf-cloud/windkraft/pull/21))
- wire the engine and the runner hub into the server ([#22](https://github.com/ostendorf-cloud/windkraft/pull/22))
- **web:** add projects, the workflow editor, runners and settings ([#18](https://github.com/ostendorf-cloud/windkraft/pull/18))
- add the scheduler, the run results, the brief and web push ([#19](https://github.com/ostendorf-cloud/windkraft/pull/19))
- add the Helm chart of the application ([#14](https://github.com/ostendorf-cloud/windkraft/pull/14))
- **runnerhub:** add the runner connection, recordings and run handlers ([#15](https://github.com/ostendorf-cloud/windkraft/pull/15))
- add the transition function, the task handlers and the event stream ([#16](https://github.com/ostendorf-cloud/windkraft/pull/16))
- **web:** add the task flows on the shared UI library ([#12](https://github.com/ostendorf-cloud/windkraft/pull/12))
- add the schema and the resource handlers ([#9](https://github.com/ostendorf-cloud/windkraft/pull/9))
- **runner:** add the runner ([#7](https://github.com/ostendorf-cloud/windkraft/pull/7))
- add the app image with a static file server ([#10](https://github.com/ostendorf-cloud/windkraft/pull/10))
- **auth:** add the sign-in with GitHub and the session check ([#8](https://github.com/ostendorf-cloud/windkraft/pull/8))
- add the web app skeleton ([#5](https://github.com/ostendorf-cloud/windkraft/pull/5))
- **api:** add triage steps, suggestions and settings ([#6](https://github.com/ostendorf-cloud/windkraft/pull/6))
- add the Go server skeleton ([#4](https://github.com/ostendorf-cloud/windkraft/pull/4))
- **api:** add the API contract of version 1 ([#2](https://github.com/ostendorf-cloud/windkraft/pull/2))

### Bug Fixes

- serve the documentation on docs.windkraft.dev ([#69](https://github.com/ostendorf-cloud/windkraft/pull/69))
- **release:** try the first push of the chart again ([#64](https://github.com/ostendorf-cloud/windkraft/pull/64))
- point the default docs address at windkraft.dev/docs ([#63](https://github.com/ostendorf-cloud/windkraft/pull/63))
- resolve the code scanning alerts ([#61](https://github.com/ostendorf-cloud/windkraft/pull/61))
- **chart:** open the metrics port only to named sources ([#57](https://github.com/ostendorf-cloud/windkraft/pull/57))
- **deps:** move zod to version 4 ([#47](https://github.com/ostendorf-cloud/windkraft/pull/47))
- tighten the settings of the static server and fuzz them ([#38](https://github.com/ostendorf-cloud/windkraft/pull/38))
- **deps:** update dependencies with known advisories ([#40](https://github.com/ostendorf-cloud/windkraft/pull/40))
- **web:** make create dialogs reachable from empty lists and rewrite the help texts ([#33](https://github.com/ostendorf-cloud/windkraft/pull/33))
- **web:** reach the local API under the host of its cookie ([#27](https://github.com/ostendorf-cloud/windkraft/pull/27))
- **runnerhub:** follow up on the second review of the hub ([#20](https://github.com/ostendorf-cloud/windkraft/pull/20))
- **runner:** follow up on the runner review ([#13](https://github.com/ostendorf-cloud/windkraft/pull/13))
- **auth:** follow up on the sign-in review ([#11](https://github.com/ostendorf-cloud/windkraft/pull/11))
