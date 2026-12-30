# ADR 18: Spool claims expire

- Status: accepted
- Date: 2026-12-29

## Context

A recorder claims a spooled batch by renaming it, inserts its events, then deletes it. Agents kill slow hooks, and machines crash. A recorder that died after the rename left a `.draining` file that nothing read again, and `doctor` didn't mention it. One that died while writing a batch left a hidden `.tmp` file, with the same result.

## Decision

- **A claim is a lease.** Its name says when it was taken: `<batch>.<unix nanos>-<pid>.draining`. After one minute, the next `record` or `purge` takes the batch back with a rename, so only one process gets it. `record` gives up after 2 s, so a live claim is far from expiring.
- **Temp files expire too,** by modification time. A whole one is recovered. A cut one doesn't parse, so it becomes `.bad`, as any unreadable batch does.
- **Taking a slow owner's claim is safe.** `Insert` skips events already in the log, and every claim has its own name, so the old owner can't delete or rename the new owner's file.
- **A time in the future expires as well,** or setting the clock back could hold a claim for good.
- **Claims from older versions** have no time in their name. The file's modification time is used, which is when the batch was spooled.
- **`doctor` reports expired files as interrupted.** Files in use are not a problem, so it doesn't list them.

## Alternatives

- **File locks (`flock`):** no waiting time, but it needs code per platform and is unreliable on some network folders.
- **Checking whether the pid is alive:** pids are reused, and mean nothing across containers that share a folder.

## Consequences

- After a crash, events can take a minute, plus the wait for the next `record`, to reach the log.
- Recovered events get a later sequence number than events recorded meanwhile. Their timestamps are right.
- An event purged between its insert and the recovery of its batch would come back. `purge` drains the spool first and says when a batch is still in use, which leaves only that case.
- Batches aren't synced to disk with `fsync`, so a power loss can still lose recent ones.
