import type { Ref } from 'vue'

/**
 * Asks before a person leaves a page with unsaved changes. Navigation inside the app opens a dialog
 * of the app: `open` is its state, `leave` goes on, `stay` stays. Closing the tab or reloading shows
 * the dialog of the browser, which is the only one that can stop that.
 */
export function useUnsavedGuard(dirty: Ref<boolean>) {
  const router = useRouter()
  const open = ref(false)
  let pending: string | null = null
  let allowed = false

  onBeforeRouteLeave((to) => {
    if (allowed || !dirty.value) return true
    pending = to.fullPath
    open.value = true
    return false
  })

  function leave() {
    allowed = true
    open.value = false
    if (pending) void router.push(pending)
  }

  function stay() {
    open.value = false
    pending = null
  }

  function warn(event: BeforeUnloadEvent) {
    if (dirty.value) event.preventDefault()
  }
  onMounted(() => window.addEventListener('beforeunload', warn))
  onBeforeUnmount(() => window.removeEventListener('beforeunload', warn))

  return { open, leave, stay }
}
