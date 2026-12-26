---
status: accepted
date: 2026-12-26
---

# A source belongs to one person

## Context

A source of issues was one for the whole server: everyone who signed in saw, changed and deleted every source and decided about every item. windkraft reads GitHub with its App and Linear with one API key, so a source shows what those credentials see, whoever added it.

## Options

Who sees a source and its items:

- Everyone who may sign in.
- Only the person who added it.

How read access to a Linear team is checked:

- The operator maps each GitHub login to a Linear email in a server setting.
- The sign-in also asks GitHub for the verified email and matches it to a Linear user.
- Each person stores a Linear API key of their own.
- Nobody can add or move a Linear source any more.

Whether two people can add the same repository or team:

- Yes, one source each.
- No, one per server.

What happens when the owner of a source loses access:

- The server checks again and switches the source off.
- The server checks only when the source is added.

## Decision

A source belongs to the person who adds it. Only this person sees, changes, switches off and deletes it, and only they see and decide its incoming items. A foreign source answers like one that does not exist.

- A server setting names the Linear email of each GitHub login. Allowed are public teams and teams where that Linear user is a member.
- Two people may each have a source for the same repository or team, with their own items and rules.
- The reconcile run, every 10 minutes, checks the allowed login and the read access again and switches the source off when either is gone.

## Consequences

- One issue can get two tasks and two status comments, when two people start it.
- A person who loses access keeps receiving issues for up to 10 minutes.
- A source cannot be shared or handed over.
- Tasks stay visible to everyone, also those made from an item.
