<div align="center">

<h1>s2replay</h1>

<p><b>Fast, streaming Source 2 replay parser and analysis library for Deadlock, in Go and Blood.</b></p>

<a href="#getting-started"><img alt="Install" src="https://img.shields.io/badge/Install-2b2b2b?style=for-the-badge&logo=github&logoColor=white"></a>
<a href="https://pkg.go.dev/github.com/paralin/s2replay"><img alt="Go Reference" src="https://img.shields.io/badge/Go_Reference-00ADD8?style=for-the-badge&logo=go&logoColor=white"></a>

<p>
<img alt="Go 1.25" src="https://img.shields.io/badge/Go-1.25-00ADD8?style=flat-square&logo=go&logoColor=white">
<img alt="Blood v0.0.19+" src="https://img.shields.io/badge/Blood-v0.0.19+-b3261e?style=flat-square">
<img alt="Source 2 PBDEMS2" src="https://img.shields.io/badge/Source_2-PBDEMS2-2b2b2b?style=flat-square">
<img alt="Deadlock" src="https://img.shields.io/badge/Game-Deadlock-e4572e?style=flat-square">
<img alt="License: MIT" src="https://img.shields.io/badge/License-MIT-green?style=flat-square">
</p>

</div>

**s2replay** decodes [Source 2] (`PBDEMS2`) replay files and turns them into a
typed, attributed event stream for [Deadlock]. It reads `.dem` files one command
at a time, decodes network and Citadel user messages, tracks entity and
active-modifier state, and ships libraries and command-line tools for event
export, streaming analysis, match timelines, and clip cutting.

The repository holds two implementations side by side, one in Go and one in
[Blood]. They share the schemas, the command names and the output formats. The
Go library is the stable one, and the [Blood library](#blood-library) is
experimental.

[Source 2]: https://developer.valvesoftware.com/wiki/Source_2
[Deadlock]: https://store.steampowered.com/app/1422450/Deadlock/
[Blood]: https://github.com/anomalyco/blood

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

This section covers Go. [Blood library](#blood-library) covers Blood.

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

## Blood library

The Blood library is experimental. It is designed around what replay consumers
read, to use less memory and allocate less for each tick:

- It compiles send tables to flat slots, and it skips the entity classes,
  messages, string tables and modifiers that the consumer does not ask for. A
  wanted class is decoded whole.
- Events, intervals and clips take bounded memory for any length of match. A
  timeline grows only with its result.
- Its packages need no capabilities, except `demo/file`, `clip/file` and the
  commands.

| Layer | Responsibility |
| --- | --- |
| `protocol/` | Reflect-free Blood Protobuf codecs for Source 2 demo/net/user messages and `ReplayEvent` (`caps: []`). |
| `wire/` | Bit reader, Snappy block decompressor, Huffman field-path decoder, and Source 2 quantized float codecs (`caps: []`). |
| `demo/` | Streaming `PBDEMS2` container reader, string tables, sendtable compiler, flat-slot entity store, and selective class, message, and table masks (`caps: []`). `demo/names` has the schema's names, and `demo/file` is the `.Fs` adapter. |
| `events/` | Deadlock event attribution (damage, neutral camp damage, kills, abilities, purchases, modifiers, troopers, projectiles, match clock), with JSON Lines in `events/jsonl` (`caps: []`). |
| `analysis/` | Codecs of the analysis records and `MatchTimeline`, streaming interval analyzer, fixed-step `MatchTimeline` builder (`timeline`), exact-tick runback facts (`runback`), and world census and segment/teamfight evidence (`evidence`) (`caps: []`). |
| `clip/` | `PBDEMS2` tick-range cutter, demo joiner, fingerprint, and camera-stripper (`caps: []` core + thin `.Fs` adapter in `clip/file`). |
| `json/`, `digest/` | JSON writer, and a SHA-256 that names demo files. Nobody has reviewed the digest for security, so use it for no secret and no signature (`caps: []`). |
| `cmd/**` | Command-line tools (`s2replay`, `democlip`, `demolayout`, `demomoments`, `runback-facts`) on `blood-cli`. |

Install [Blood] (`v0.0.19+`), then run these from the repository root:

```sh
blood check               # Type-check all packages
blood lint                # Run Blood's linter
blood test                # Run the Blood tests
blood build cmd/s2replay  # Build the s2replay command
```

The Blood commands take the same subcommands as the Go ones, and add
`s2replay timeline`:

```sh
# Write the whole match as one MatchTimeline message, with a track of each hero
s2replay timeline --track-step 0.1 match.dem > timeline.pb

# Print the world at one tick, or at a time on the match clock
runback-facts --demo match.dem --tick 63280
runback-facts --demo match.dem --clock 600

# Join two ranges of ticks into one demo that the game plays from its start
democlip -o clip.dem --strip-camera match.dem:60000-60500 match.dem:120000-

# Compare the send tables and classes of demos. Only equal ones can be joined
democlip --fingerprint a.dem b.dem

# List the commands of a demo, and the messages in a range of ticks
demolayout match.dem 100-120

# Find chat, kills, streaks, shots, parries and game states worth a clip
demomoments match.dem
```

### Benchmarks: Blood vs Go

Measured on a 340 MB Deadlock replay (match `147391792`, 1,994,852 events) on
Linux x86-64, producing byte-identical event and timeline output:

| Workload | Go wall time | Blood wall time | Speedup | Go peak RSS | Blood peak RSS | Memory ratio |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `s2replay emit --format pb` | 18.40 s | 6.01 s | 3.1x | 79 MB | 27 MB | 2.9x less |
| `s2replay analyze --format pb` | 15.09 s | 4.15 s | 3.6x | 80 MB | 20 MB | 4.0x less |
| `MatchTimeline` | 16.16 s | 5.08 s | 3.2x | 137 MB | 59 MB | 2.3x less |
| `runback-facts` | 17.82 s | 3.46 s | 5.2x | 4,801 MB | 32 MB | 150x less |
| `democlip` | 1.83 s | 0.45 s | 4.1x | 778 MB | 34 MB | 22.9x less |
| `demomoments` | 20.50 s | 2.41 s | 8.5x | 985 MB | 12 MB | 82.1x less |

The largest gains come from selective class, message, and string-table masks
(`demomoments` and `runback-facts` skip decoding fields they never read) and
streaming cuts (`democlip` and `runback-facts` avoid buffering the full demo in
memory).

### Differences from the Go library

- **Position samples**: The Go library also reads message 145, a particle
  message, as the position of a hero. This library does not, so it leaves out
  the few false samples that result.
- **Kill streaks**: A streak of a pawn that no player is known for has the
  player slot -1.
- **Numbers**: A value that is not finite becomes zero outside entity samples,
  because JSON has no form for it.
- **Runback facts**: Open modifiers stand in the order of their start tick and
  then their subclass.
- **Clips**: `democlip` refuses a range without commands, and it writes the
  output file only when the whole clip succeeds.
- **Moments**: `demomoments` measures the distance of a parry at its own tick.
- **Flags**: Long flags take two dashes.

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
make test      # Run the Go test suite
make lint      # Run golangci-lint
make verify    # Check parser source digest, tests, and go vet
make gen       # Regenerate the Go code in protocol/ and dispatch_generated.go
make genblood  # Regenerate the Blood codecs from the same schemas
```

The `.proto` files in [`protocol`](protocol) and [`analysis`](analysis) are the
only copies, and both the Go and the Blood codecs beside them come from there.
`make gen` takes the Deadlock schemas from the pinned `generator/Protobufs`
submodule. Never edit a generated file by hand. See
[CONTRIBUTING.md](CONTRIBUTING.md) for commit conventions and digest update
instructions.

## License

MIT. See [LICENSE](LICENSE).
