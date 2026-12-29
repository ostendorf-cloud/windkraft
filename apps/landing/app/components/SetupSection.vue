<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight, Server, ShieldAlert } from '@lucide/vue'
import {
  helmSecrets,
  installCommands,
  installWays,
  localSignIn,
  runnerToken,
  valuesFiles,
  valuesVariants,
} from '../../shared/install'

// What to do after the first command, for the way chosen in the hero. The values file of the
// chart exists in two variants, with a host for each component and with one host and paths.
const { t } = useI18n()
const links = useSiteLinks()
const { way, variant, chooseWay, chooseVariant } = useInstallWay()
const names = {
  helm: 'install.helm',
  runner: 'install.runner',
  brew: 'install.brew',
  local: 'install.local',
} as const
const variantNames = { hosts: 'setup.variantHosts', paths: 'setup.variantPaths' } as const
const selectedWay = computed({ get: () => way.value, set: (value: string) => chooseWay(value) })
const selectedVariant = computed({
  get: () => variant.value,
  set: (value: string) => chooseVariant(value),
})
</script>

<template>
  <section aria-labelledby="setup" class="section-edge px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="setup"
      :eyebrow="t('setup.eyebrow')"
      :icon="Server"
      :title="t('setup.title')"
      :intro="t('setup.intro')"
    />
    <div class="mx-auto mt-10 max-w-3xl">
      <UiTabs v-model="selectedWay">
        <UiTabsList class="h-auto w-full flex-wrap sm:w-fit" :aria-label="t('install.label')">
          <UiTabsTrigger v-for="item in installWays" :key="item" :value="item" class="px-4 py-1.5">
            {{ t(names[item]) }}
          </UiTabsTrigger>
        </UiTabsList>

        <UiTabsContent value="helm" class="mt-4 flex flex-col gap-6">
          <p class="text-muted-foreground">{{ t('setup.helmNeeds') }}</p>
          <div class="flex flex-col gap-2">
            <h3 class="font-semibold">{{ t('setup.helmSecrets') }}</h3>
            <CodeBlock :code="helmSecrets.code" :title="helmSecrets.file" />
          </div>
          <div class="flex flex-col gap-2">
            <h3 class="font-semibold">{{ t('setup.helmValues') }}</h3>
            <UiTabs v-model="selectedVariant">
              <UiTabsList class="h-auto w-full flex-wrap sm:w-fit" :aria-label="t('setup.variantLabel')">
                <UiTabsTrigger v-for="item in valuesVariants" :key="item" :value="item" class="px-4 py-1.5">
                  {{ t(variantNames[item]) }}
                </UiTabsTrigger>
              </UiTabsList>
              <UiTabsContent v-for="item in valuesVariants" :key="item" :value="item">
                <CodeBlock :code="valuesFiles[item].code" :title="valuesFiles[item].file" />
              </UiTabsContent>
            </UiTabs>
          </div>
          <div class="flex flex-col gap-2">
            <h3 class="font-semibold">{{ t('setup.helmInstall') }}</h3>
            <CodeBlock :code="installCommands.helm" prompt />
          </div>
        </UiTabsContent>

        <UiTabsContent value="runner" class="mt-4 flex flex-col gap-6">
          <p class="text-muted-foreground">{{ t('setup.runnerNeeds') }}</p>
          <div class="flex flex-col gap-2">
            <h3 class="font-semibold">{{ t('setup.runnerToken') }}</h3>
            <CodeBlock :code="runnerToken.code" :title="runnerToken.file" />
          </div>
          <div class="flex flex-col gap-2">
            <h3 class="font-semibold">{{ t('setup.runnerStart') }}</h3>
            <CodeBlock :code="installCommands.runner" prompt />
          </div>
        </UiTabsContent>

        <UiTabsContent value="brew" class="mt-4 flex flex-col gap-6">
          <p class="text-muted-foreground">{{ t('setup.brewNeeds') }}</p>
          <div class="flex flex-col gap-2">
            <h3 class="font-semibold">{{ t('setup.brewInstall') }}</h3>
            <CodeBlock :code="installCommands.brew" prompt />
          </div>
          <div class="flex flex-col gap-2">
            <h3 class="font-semibold">{{ t('setup.runnerToken') }}</h3>
            <CodeBlock :code="runnerToken.code" :title="runnerToken.file" />
          </div>
        </UiTabsContent>

        <UiTabsContent value="local" class="mt-4 flex flex-col gap-6">
          <p class="text-muted-foreground">{{ t('setup.localNeeds') }}</p>
          <div class="flex flex-col gap-2">
            <h3 class="font-semibold">{{ t('setup.localStart') }}</h3>
            <CodeBlock :code="installCommands.local" prompt />
          </div>
          <p class="text-muted-foreground">
            {{ t('setup.localSignIn') }}
            <code class="font-mono text-sm break-all text-foreground">{{ localSignIn }}</code>
          </p>
        </UiTabsContent>
      </UiTabs>
    </div>

    <div
      class="mx-auto mt-14 flex max-w-6xl flex-col gap-4 rounded-xl border bg-card p-6 sm:flex-row sm:items-start sm:gap-6 sm:p-8"
    >
      <ShieldAlert class="size-6 shrink-0 text-primary" aria-hidden="true" />
      <div class="flex flex-col gap-3">
        <h3 class="text-lg leading-snug font-semibold">{{ t('setup.securityTitle') }}</h3>
        <p class="max-w-3xl text-muted-foreground">{{ t('setup.securityText') }}</p>
        <div v-for="url in links.security ? [links.security] : []" :key="url" :data-ss-any="url">
          <UiButton as-child variant="outline" size="sm">
            <a :href="url">{{ t('setup.securityLink') }}<ArrowRight aria-hidden="true" /></a>
          </UiButton>
        </div>
      </div>
    </div>
  </section>
</template>
