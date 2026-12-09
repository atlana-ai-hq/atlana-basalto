Synthetic Moons root (`.moons`) for `basalto import moons` tests. The line
formats follow atlana-moons `internal/store` (log.jsonl `Record`, channel
`ChannelRecord`, `v: 1`). No real data.

- `iso`: memory isolated (writes `moon:iso`), retention_days 30
- `custom`: isolated with a custom namespace `moon-ui`
- `shr`: memory shared; its retention_days is ignored (shared keeps the global default)
- `off`: memory off; `nomem`: no memory block (= off). Neither is imported.
- `channels/build.jsonl`: a moon's channel summary, a group decision, a goal and
  a plain message (only the first two are decisions); line 5 has `v: 2`.
