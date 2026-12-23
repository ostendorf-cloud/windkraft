### Four fields of a host can be null in the API

**Do:** If you read hosts through the API or `windkraft hosts list -o json`, accept `null` for `address`, `port`, `login_user` and `public_key`.
**Where:** `GET /v1/hosts` and `GET /v1/hosts/{host_id}`, field `connection`
**Otherwise:** A client that expects text or a number fails on a host that was added with its command.
