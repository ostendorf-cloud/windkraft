### An API token can no longer add or remove push subscriptions

**Do:** Look for push subscriptions that a script made with a token, and turn on "Notify me on this device" in the web app instead.
**Where:** Settings, card Notifications
**Otherwise:** The script gets `403 session_required`. Subscriptions that exist stay.
