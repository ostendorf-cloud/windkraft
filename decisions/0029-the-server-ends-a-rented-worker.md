---
status: accepted
date: 2027-01-01
---

# The server ends a rented worker

## Context

A person rents a Hetzner server as a runner for some hours. Something has to delete it at the end, also while the computer of the person is off. Its disk is gone after that, and a task may have work there that is not pushed.

## Options

- The Windkraft server ends the rental and holds a Hetzner token.
- A scheduled job on another machine ends it with its own token.

For work that is not pushed: keep the server and tell a person, push the work to a rescue branch, or delete it at the end of the booked hours.

## Decision

A person decided the first option of each.

- The server holds the token of a Hetzner project that has nothing but rentals. It deletes by the label of a rental and never buys.
- Buying stays with the person: the command line tool shows the price, asks and buys with `hcloud` and the context of the person. Before the purchase the server proves with a firewall that its token sees the same project.
- A server is deleted only after its machine proved that the work of every task is pushed. Otherwise it stays, takes no new work and a person gets a message every 24 hours. It may cost more than the quote.
- The host key goes into the cloud-init data and is replaced in the first session. The token that adds the machine goes over that session.

[0020](0020-a-host-is-reached-only-through-its-service.md) stays as it is: the server reaches the machine only through its service, whose removal can now demand that all work is pushed. The server keeps no address and no key of the machine.

## Consequences

- Whoever controls the server can delete everything in the Hetzner project of the rentals.
- A server that is not reachable and had work stays until a person looks at it.
- `windkraft rentals continue` works only on the computer that started the rental, because only that one has the host key.
- No command of Windkraft discards work. A person removes it on the machine over SSH.
