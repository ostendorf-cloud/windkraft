<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError } from '@windkraft/api-client'
import { maxRuleChars, maxRules, maxRulesBytes, parseRules, type ParsedLine } from '~/utils/rules-text'

// Several rules in one step: pasted text, what each line becomes, and a save of all or none.
const open = defineModel<boolean>('open', { required: true })

const { t, locale } = useI18n()
const notify = useNotify()
const chat = useChatMutations()
const { rules, projects, loaded, status, error, retry } = useRulesAndProjects()

const text = ref('')
const failure = ref<string | null>(null)
const busy = ref(false)

watch(open, (value) => {
  if (!value) return
  text.value = ''
  failure.value = null
})
watch([text, loaded], () => (failure.value = null))

const parsed = computed(() => parseRules(text.value, projects.items.value, rules.data.value?.items ?? []))
const number = (value: number) => new Intl.NumberFormat(locale.value).format(value)

/** The line below the text of a row: where it stands, for what it is and how long it is. */
function partsOf(line: ParsedLine) {
  const at = t('orchestrator.settings.rules.import.line', { line: line.line })
  if (line.kind === 'heading') return [at]
  return [
    at,
    line.projectId !== undefined && (line.projectName ?? t('orchestrator.settings.rules.allProjects')),
    t('orchestrator.settings.rules.import.chars', { count: line.chars, max: maxRuleChars }),
  ]
}

function refusalText(): string | null {
  if (!loaded.value) return t('orchestrator.settings.rules.import.refused.notLoaded')
  const refusal = parsed.value.refusal
  if (!refusal) return null
  if (refusal.reason === 'line') {
    return t('orchestrator.settings.rules.import.refused.line', {
      line: refusal.line,
      problem: t(`orchestrator.settings.rules.import.state.${refusal.state}`),
    })
  }
  return t(`orchestrator.settings.rules.import.refused.${refusal.reason}`, {
    max: number(refusal.reason === 'tooMany' ? maxRules : maxRulesBytes),
  })
}

/** What the server refused. A field names the entry of the request, so it names a line of the text. */
function serverText(error: unknown, lines: number[]): string {
  if (error instanceof ApiError && error.code === 'conflict')
    return t('orchestrator.settings.rules.import.refused.conflict')
  const field = error instanceof ApiError ? error.problem?.errors?.[0]?.field : undefined
  const entry = /^rules\[(\d+)\]/.exec(field ?? '')
  const line = entry ? lines[Number(entry[1])] : undefined
  return line === undefined
    ? failureText(error, t)
    : t('orchestrator.settings.rules.import.refused.server', { line })
}

async function submit() {
  if (busy.value) return
  failure.value = refusalText()
  if (failure.value) return
  const added = parsed.value.added
  busy.value = true
  try {
    await chat.importRules.mutateAsync({
      rules: added.map((rule) => ({ text: rule.text, project_id: rule.project_id, enabled: true })),
    })
    open.value = false
    notify.success(t('orchestrator.settings.rules.import.saved', { count: added.length }, added.length))
  } catch (error) {
    failure.value = serverText(
      error,
      added.map((rule) => rule.line),
    )
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    wide
    :title="t('orchestrator.settings.rules.import.title')"
    :description="t('orchestrator.settings.rules.import.description')"
    :submit-label="t('orchestrator.settings.rules.import.save')"
    :busy="busy"
    :failure="failure"
    @submit="submit"
  >
    <TextAreaField
      v-model="text"
      :label="t('orchestrator.settings.rules.import.text')"
      :hint="t('orchestrator.settings.rules.import.hint')"
      :rows="8"
      mono
    />
    <!-- Without the rules and every project, a right heading would read as unknown. -->
    <ViewState :status="status" :error="error" :count="1" @retry="retry">
      <template v-if="parsed.lines.length > 0">
        <ul
          class="flex max-h-72 min-w-0 flex-col gap-2 overflow-y-auto"
          :aria-label="t('orchestrator.settings.rules.import.preview')"
          tabindex="0"
        >
          <li v-for="line in parsed.lines" :key="line.line" class="min-w-0">
            <ListRow :title="line.text" :line="partsOf(line)">
              <template v-if="line.state" #badges>
                <UiBadge :variant="line.state === 'exists' ? 'outline' : 'destructive'">
                  {{ t(`orchestrator.settings.rules.import.state.${line.state}`) }}
                </UiBadge>
              </template>
            </ListRow>
          </li>
        </ul>
        <div class="text-sm tabular-nums" data-testid="rules-sum">
          <p>
            {{
              t(
                'orchestrator.settings.rules.import.count',
                { count: parsed.added.length },
                parsed.added.length,
              )
            }}
          </p>
          <p>
            {{
              t('orchestrator.settings.rules.import.bytes', {
                bytes: number(parsed.bytes),
                max: number(maxRulesBytes),
              })
            }}
          </p>
        </div>
      </template>
    </ViewState>
  </FormDialog>
</template>
