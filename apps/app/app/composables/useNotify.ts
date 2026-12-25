// SPDX-License-Identifier: Elastic-2.0

import { toast } from 'vue-sonner'

/** The visible result of a change: a toast with the text, or with the text of the failed request. */
export function useNotify() {
  const { t } = useI18n()
  return {
    success(text: string, action?: { label: string; onClick: () => void }) {
      toast.success(text, action ? { action } : undefined)
    },
    error(text: string) {
      toast.error(text)
    },
    failure(error: unknown) {
      toast.error(failureText(error, t))
    },
  }
}
