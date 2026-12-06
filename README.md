<div align="center">

<h1>s2replay</h1>

<p><b>Fast, streaming Source 2 replay parser and analysis library for Deadlock.</b></p>

<a href="#getting-started"><img alt="Install" src="https://img.shields.io/badge/Install-2b2b2b?style=for-the-badge&logo=github&logoColor=white"></a>
<a href="https://pkg.go.dev/github.com/paralin/s2replay"><img alt="Go Reference" src="https://img.shields.io/badge/Go_Reference-00ADD8?style=for-the-badge&logo=go&logoColor=white"></a>

<p>
<img alt="Go 1.25" src="https://img.shields.io/badge/Go-1.25-00ADD8?style=flat-square&logo=go&logoColor=white">
<img alt="Source 2 PBDEMS2" src="https://img.shields.io/badge/Source_2-PBDEMS2-2b2b2b?style=flat-square">
<img alt="Deadlock" src="https://img.shields.io/badge/Game-Deadlock-e4572e?style=flat-square">
<img alt="License: MIT" src="https://img.shields.io/badge/License-MIT-green?style=flat-square">
</p>

</div>

**s2replay** decodes [Source 2] (`PBDEMS2`) replay files in pure Go and turns
them into a typed, attributed event stream for [Deadlock]. It reads `.dem` files
one command at a time, decodes network and Citadel user messages, tracks entity
and active-modifier state, and ships both a Go library and command-line tools
for event export, streaming analysis, match timelines, and clip cutting.

[Source 2]: https://developer.valvesoftware.com/wiki/Source_2
[Deadlock]: https://store.steampowered.com/app/1422450/Deadlock/

```go
f, err := os.Open("match.dem")
if err != nil {
	log.Fatal(err)
}
defer f.Close()

p, err := s2replay.NewParserFromReader(context.Background(), f)
if err != nil {
	log.Fatal(err)
}
for {
	ev, err := p.NextEvent()
	if errors.Is(err, io.EOF) {
		break
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%.2fs %-16s slot=%d\n", ev.GameTime, ev.Type, ev.PlayerSlot)
}
```

> **Deadlock first.** The current release targets Deadlock (Citadel) replays.
> The event stream is at schema version `1` and the streaming analysis output is
> at schema version `3`.

## Getting started

Add the library to a Go module (requires Go 1.25+):

```sh
go get github.com/paralin/s2replay
```

Or install the `s2replay` command line:

```sh
go install github.com/paralin/s2replay/cmd/s2replay@latest
```

Then inspect a replay, stream its events, or run replay-local analysis:

```sh
# Print file header, tick span, and command counts
s2replay parse match.dem

# Stream attributed events as JSON Lines or length-delimited protobufs
s2replay emit --format jsonl match.dem
s2replay emit --format pb match.dem > events.pb

# Stream inventory intervals, modifier intervals, and optional combat windows
s2replay analyze --format jsonl --combat-gap 8 --combat-events damage,modifier match.dem
```

## Event stream

`s2replay emit` writes every event as a JSON object per line (`--format jsonl`)
or as length-delimited `ReplayEvent` protobuf frames (`--format pb`, one varint
byte count followed by message bytes). Each event carries a common envelope:

| Field            | Type      | Meaning                                                                             |
| ---------------- | --------- | ----------------------------------------------------------------------------------- |
| `schema_version` | integer   | Event schema version (currently `1`).                                               |
| `type`           | string    | Event kind (listed below).                                                          |
| `tick`           | integer   | Demo tick, with pre-game sentinel ticks normalized to `0`.                          |
| `game_time`      | number    | Parser game time in seconds.                                                        |
| `entity`         | integer   | Primary entity index, or `-1` when the event is not entity-owned.                   |
| `entity_serial`  | integer   | Entity handle serial number when present, disambiguating reused entity slots.       |
| `player_slot`    | integer   | Deadlock player slot, or `-1` when not attributed.                                  |
| `owned_items`    | integer[] | Attributed player's current item ability IDs on attacker-side and purchase events.  |

Type-specific payloads live under a key matching `type` (except `trooper_sample`
and `projectile_sample`, which populate `entity_sample`):

- **Combat & match:** `damage` (attacker, victim, inflictor, ability, pre/post
  health and shield, absorbed, crit, effectiveness), `damage_summary`,
  `kill_streak`, `post_match`, and `objective_event`.
- **Entities & world:** `entity_sample` (hero health, shield, position, velocity,
  facing, and handle serials), `controller_sample` (scoreboard state),
  `trooper_sample` (lane troopers, up to 4 Hz per trooper), and
  `projectile_sample` (ability projectiles in flight).
- **Abilities & movement:** `ability_cast` (every ability or item cooldown start,
  including movement), `ability_charges`, `important_ability_used`,
  `ability_notify`, `jump_state`, and `stamina_consumed`.
- **Items & modifiers:** `purchase` (buys, sells, quickbuy, source) and
  `modifier` (add, refresh, and remove with duration, caster, parent, and stack
  count).

## Analysis

The [`analysis`](analysis) package (`github.com/paralin/s2replay/analysis`)
derives replay-local timelines, snapshots, and evidence from parsed events. It
uses only the replay itself—no external API calls, static item catalogs, or
hard-coded fight heuristics.

| Entry point                                           | Purpose                                                                                             |
| ----------------------------------------------------- | --------------------------------------------------------------------------------------------------- |
| `Analyze(src, opts, emit)`                            | Constant-memory streaming pass emitting header, inventory intervals, modifier intervals, combat windows, and quality summary. |
| `Build(events)` / `BuildCombatWindows(events, opts)`  | In-memory builders over a slice of events with caller-owned combat window policy.                   |
| `BuildMatchTimeline(p)` / `ReadMatchTimeline(p, opts)`| Fixed-step `MatchTimeline` protobuf with hero tracks, hits, casts, purchases, objectives, map objects, troopers, melees, parries, stuns, and projectiles. |
| `ExtractRunbackFacts(demo, req)`                      | Exact-tick hero, equipment, modifier, objective, and server-clock state with parser provenance.     |
| `ExtractWorldCensus(parser, tick)`                    | Bounded entity census at a specific tick, including heroes and non-player entities.                 |
| `ExtractReplaySegmentEvidence` / `ExtractTeamfightEvidence` | Deterministic segment and teamfight evidence windows with participant correspondence checks.  |

`s2replay analyze [--format jsonl|pb]` exposes `analysis.Analyze` for non-Go
consumers (schema version `3`). Combat windows are opt-in: pass `--combat-gap`
(in seconds) and optionally `--combat-events` (`damage`, `modifier`, `purchase`,
`entity_sample`).

## Command-line tools

| Command                                | Purpose                                                                                       |
| -------------------------------------- | --------------------------------------------------------------------------------------------- |
| [`cmd/s2replay`](cmd/s2replay)         | Parse headers/ticks (`parse`), export events (`emit`), and stream analysis (`analyze`).       |
| [`cmd/democlip`](cmd/democlip)         | Cut tick ranges out of `PBDEMS2` demos and join them into a playable demo (`-o`, `-fingerprint`, `-strip-camera`). |
| [`cmd/runback-facts`](cmd/runback-facts) | Extract exact-tick (`-tick`) or match-time (`-clock`) replay state as JSON.                 |
| [`cmd/demolayout`](cmd/demolayout)     | Inspect container header offsets, full-packet ticks, and inner packet message histograms.     |
| [`cmd/demomoments`](cmd/demomoments)   | Fast disk-speed scan for clip-worthy moments (kills, streaks, chat, parries, state changes).  |

## Why s2replay

- **Streaming by default.** `NewParserFromReader` reads one outer demo command
  at a time, and `analysis.Analyze` emits records as intervals close, keeping
  memory bounded regardless of match length.
- **Reflect-free protobufs.** Generated bindings in [`protocol`](protocol) use
  [protobuf-go-lite], avoiding reflection on the wire decode path.
- **Minimal dependencies.** Pure Go with a small dependency tree—Snappy
  decompression, `protobuf-go-lite`, and EasyJSON.
- **Deterministic and replay-local.** Every output is derived strictly from the
  `.dem` bytes, and `identity.go` tracks a verified digest of the parser and
  analysis source for reproducible extraction.

[protobuf-go-lite]: https://github.com/aperturerobotics/protobuf-go-lite

## Development

```sh
make test    # Run the Go test suite
make lint    # Run golangci-lint
make verify  # Check parser source digest, tests, and go vet
make gen     # Regenerate protocol/ and dispatch_generated.go
```

The Deadlock protocol bindings under [`protocol`](protocol) are generated from
the pinned `generator/Protobufs` submodule via `make gen` and are never
hand-edited. See [CONTRIBUTING.md](CONTRIBUTING.md) for commit conventions and
digest update instructions.

## License

MIT. See [LICENSE](LICENSE).
