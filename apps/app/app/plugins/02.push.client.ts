// SPDX-License-Identifier: Elastic-2.0

// Checks the push subscription of the device once a person is signed in, wherever they are in the app.
// The setting in the account menu may never be opened, and a subscription of the person who was signed in
// before must not keep sending to this device.
export default defineNuxtPlugin({
  name: 'windkraft-push',
  dependsOn: ['windkraft-settings'],
  setup(nuxtApp) {
    if (!nuxtApp.$api) return
    const session = useSessionStore(nuxtApp.$pinia)
    watch(
      () => session.user?.id,
      (user) => {
        if (user) void reconcileSubscription(nuxtApp.$api, localStorage, user)
      },
      { immediate: true },
    )
  },
})
