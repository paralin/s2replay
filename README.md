<div align="center">

<h1>s2replay</h1>

<p><b>Fast, streaming Source 2 replay parser and analysis library for Deadlock, in Go and Blood.</b></p>

<p>
<a href="https://github.com/paralin/s2replay/actions/workflows/tests.yml"><img alt="Tests" src="https://img.shields.io/github/actions/workflow/status/paralin/s2replay/tests.yml?branch=master&style=flat-square&label=tests"></a>
<a href="https://pkg.go.dev/github.com/paralin/s2replay"><img alt="Go Reference" src="https://img.shields.io/badge/Go-reference-00ADD8?style=flat-square&logo=go&logoColor=white"></a>
<img alt="Go 1.25+" src="https://img.shields.io/badge/Go-1.25+-00ADD8?style=flat-square&logo=go&logoColor=white">
<img alt="Blood v0.0.19+" src="https://img.shields.io/badge/Blood-v0.0.19+-b3261e?style=flat-square">
<img alt="Source 2 PBDEMS2" src="https://img.shields.io/badge/Source_2-PBDEMS2-2b2b2b?style=flat-square">
<a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/License-MIT-green?style=flat-square"></a>
</p>

<p>
<a href="#quick-start">Quick start</a> ·
<a href="#getting-started">Install</a> ·
<a href="#benchmarks-blood-vs-go">Benchmarks</a> ·
<a href="#event-stream">Events</a> ·
<a href="#analysis">Analysis</a> ·
<a href="#command-line-tools">Tools</a> ·
<a href="#blood-library">Blood library</a>
</p>

</div>

**s2replay** decodes [Source 2] (`PBDEMS2`) replay files into a typed,
attributed event stream for [Deadlock]. It reads `.dem` files one command at a
time, decodes network and Citadel user messages, and tracks entity and
active-modifier state. Its packages and command-line tools export events,
analyze matches, build timelines, and cut clips.

This repository contains Go and [Blood] implementations that share the same
`.proto` schemas, command names, and output formats. The Go library is stable;
the Blood library is experimental.

[Source 2]: https://developer.valvesoftware.com/wiki/Source_2
[Deadlock]: https://store.steampowered.com/app/1422450/Deadlock/
[Blood]: https://github.com/anomalyco/blood

## Quick start

Each program prints one line for every event in `match.dem`.

**Go**

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/paralin/s2replay"
)

// stream prints the events of a replay as the parser reads them.
func stream(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	p, err := s2replay.NewParserFromReader(context.Background(), f)
	if err != nil {
		return err
	}
	for {
		ev, err := p.NextEvent()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		fmt.Printf("%.2fs %s slot=%d\n", ev.GameTime, ev.Type, ev.PlayerSlot)
	}
}

func main() {
	if err := stream("match.dem"); err != nil {
		log.Fatal(err)
	}
}
```

**Blood**

```blood
namespace quickstart

/// Lines is an event sink that writes a line of text for each event.
priv struct Lines { priv text: str = "" }

impl s2replay.events.Sink for Lines {
    fn on_event(
        mut l: Lines, world: s2replay.demo.World, fields: s2replay.events.Fields,
        move event: s2replay.events.Event,
    ) {
        let seconds = std.text.fmt_f64_fixed_ties_even(event.seconds, 2)
        l.text.push("${seconds}s ${event.body.kind().name()} slot=${event.player_slot}\n")
    }

    fn on_settled(
        mut l: Lines, world: s2replay.demo.World, fields: s2replay.events.Fields,
        command: s2replay.demo.Command,
    ) -> s2replay.demo.Flow { .Continue }
}

/// stream prints the events of a replay after each piece of the file.
priv fn stream(
    path: str,
) needs { std.sys.Fs, std.sys.Stdio } fails { s2replay.demo.file.Trouble } {
    let kinds = s2replay.events.Kinds.all()
    let demo = s2replay.demo.Demo.new(s2replay.events.mask_for(kinds))
    let events = s2replay.events.Extractor.new(kinds, Lines {})
    s2replay.demo.file.play(path, mut demo, mut events) { mut e =>
        try print(std.mem.take(mut e.sink.text))
    }?
}

/// print writes text to standard output.
priv fn print(text: str) needs { std.sys.Stdio } fails { s2replay.demo.file.Trouble } {
    try { std.sys.Stdio.write_out(std.bytes.of_str(text))? } catch {
        std.sys.IoError { kind, .. } => {
            fail s2replay.demo.file.Trouble { message: "standard output: ${kind}" }
        },
    }
}

pub fn main() -> u8 {
    provide { std.sys.Host } {
        try { stream("match.dem")?; 0 } catch {
            s2replay.demo.file.Trouble { message } => { std.sys.Stdio.eprintln(message); 1 },
        }
    }
}
```

In Go, you pull events from the parser. In Blood, the demo pushes events to a
sink, and each function declares the capabilities it needs. `stream` requests
filesystem and stdio access; `on_event` declares none, so a sink cannot open
files or print.

To decode less of a replay in Blood, request only the event kinds you need. The
demo skips messages, entity classes, and modifiers that those kinds do not read:

```blood
let kinds = s2replay.events.Kinds.of([.Damage, .Purchase])
```

## Getting started

### Add the library

**Go** 1.25 or later:

```sh
go get github.com/paralin/s2replay
```

**Blood** v0.0.19 or later (run inside your package directory, pinned to the
commit you want). The quick start requires two dependencies, with filesystem
access granted only to `demo/file`:

```sh
REPO=github:paralin/s2replay@b6d9790db45ff3521bd6e4a95d286689c249e02f
blood pkg add $REPO --path demo/file --name s2replay.demo.file --caps .Fs
blood pkg add $REPO --path events --name s2replay.events
```

The analysis examples below also need `--path analysis --name s2replay.analysis`
and `--path analysis/timeline --name s2replay.analysis.timeline`.

### Install the command line

**Go**

```sh
go install github.com/paralin/s2replay/cmd/s2replay@latest
```

**Blood**, from a checkout of this repository:

```sh
blood build cmd/s2replay -o s2replay
```

`package.lock` pins packages for Blood v0.0.19. On a newer compiler, run
`blood pkg update` once before building.

### Read a replay

These commands work with either build:

```sh
# Print file header, tick span, and command counts
s2replay parse match.dem

# Stream attributed events as JSON Lines or length-delimited protobufs
s2replay emit --format jsonl match.dem
s2replay emit --format pb match.dem > events.pb

# Stream inventory intervals, modifier intervals, and optional combat windows
s2replay analyze --format jsonl --combat-gap 8 --combat-events damage,modifier match.dem
```

## Benchmarks: Blood vs Go

**Blood runs 3.1x to 8.5x faster than Go and uses 2.3x to 150x less peak
memory.** Measured on a 340 MB Deadlock replay (match `147391792`, 1,994,852
events) on Linux x86-64, with byte-identical event and timeline output:

| Workload | Go wall time | Blood wall time | Speedup | Go peak RSS | Blood peak RSS | Memory ratio |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `s2replay emit --format pb` | 18.40 s | 6.01 s | 3.1x | 79 MB | 27 MB | 2.9x less |
| `s2replay analyze --format pb` | 15.09 s | 4.15 s | 3.6x | 80 MB | 20 MB | 4.0x less |
| `MatchTimeline` | 16.16 s | 5.08 s | 3.2x | 137 MB | 59 MB | 2.3x less |
| `runback-facts` | 17.82 s | 3.46 s | 5.2x | 4,801 MB | 32 MB | 150x less |
| `democlip` | 1.83 s | 0.45 s | 4.1x | 778 MB | 34 MB | 22.9x less |
| `demomoments` | 20.50 s | 2.41 s | 8.5x | 985 MB | 12 MB | 82.1x less |

Selective class, message, and string-table masks drive most of the speedup
(`demomoments` and `runback-facts` skip fields they never read), while streaming
cuts keep memory flat (`democlip` and `runback-facts` never buffer the full
demo).

## Why s2replay

- **Streaming by default.** Both parsers read one outer demo command at a time,
  and both analyzers emit records as intervals close, so `emit` and `analyze`
  run in bounded memory regardless of match length.
- **Reflect-free protobufs.** Both the Go bindings in [`protocol`](protocol)
  (using [protobuf-go-lite]) and the Blood codecs beside them are generated from
  the same `.proto` files.
- **Minimal dependencies.** The Go library is pure Go and depends only on
  Snappy, `protobuf-go-lite`, and EasyJSON. The Blood library uses only Blood's
  standard packages; its CLI commands add [blood-cli].
- **Deterministic and replay-local.** All output comes solely from the `.dem`
  bytes. In Go, `identity.go` tracks a verified digest of the parser and
  analysis source for reproducible runs.

[protobuf-go-lite]: https://github.com/aperturerobotics/protobuf-go-lite
[blood-cli]: https://github.com/aperturerobotics/blood-cli

> **Deadlock first.** The current release targets Deadlock (Citadel) replays.
> The event stream is at schema version `1` and the streaming analysis output is
> at schema version `3`.

## Event stream

`s2replay emit` writes one JSON object per line (`--format jsonl`) or
length-delimited `ReplayEvent` protobuf frames (`--format pb`, each prefixed
with a varint byte length). Every event shares this envelope:

| Field            | Type      | Meaning                                                                             |
| ---------------- | --------- | ----------------------------------------------------------------------------------- |
| `schema_version` | integer   | Event schema version (currently `1`).                                               |
| `type`           | string    | Event kind (listed below).                                                          |
| `tick`           | integer   | Demo tick, with pre-game sentinel ticks normalized to `0`.                          |
| `game_time`      | number    | Parser game time in seconds.                                                        |
| `entity`         | integer   | Primary entity index, or `-1` when the event is not entity-owned.                   |
| `entity_serial`  | integer   | Entity handle serial number when present, used to distinguish reused entity slots.  |
| `player_slot`    | integer   | Deadlock player slot, or `-1` when not attributed.                                  |
| `owned_items`    | integer[] | Attributed player's current item ability IDs on attacker-side and purchase events.  |

Type-specific payloads live under a key matching `type` (except `trooper_sample`
and `projectile_sample`, which populate `entity_sample`):

- **Combat and match.** `damage` (attacker, victim, inflictor, ability, pre/post
  health and shield, absorbed, crit, effectiveness), `damage_summary`,
  `kill_streak`, `post_match`, and `objective_event`.
- **Entities and world.** `entity_sample` (hero health, shield, position,
  velocity, facing, and handle serials), `controller_sample` (scoreboard state),
  `trooper_sample` (lane troopers, up to 4 Hz per trooper), and
  `projectile_sample` (ability projectiles in flight).
- **Abilities and movement.** `ability_cast` (any ability or item cooldown
  start, including movement), `ability_charges`, `important_ability_used`,
  `ability_notify`, `jump_state`, and `stamina_consumed`.
- **Items and modifiers.** `purchase` (buys, sells, quickbuy, source) and
  `modifier` (add, refresh, and remove with duration, caster, parent, and stack
  count).

## Analysis

The [`analysis`](analysis) packages derive replay-local timelines, snapshots,
and evidence from parsed events. They read only the replay, with no external API
calls, static item catalogs, or hard-coded fight heuristics.

### Combat windows

You choose which events extend a window and the maximum gap that closes it. Both
analyzers emit each window as soon as it closes.

**Go**

```go
// damageWindows prints each run of damage without a pause of more than a second.
func damageWindows(p *s2replay.Parser) error {
	windows := &analysis.CombatWindowOptions{
		MaxGap:  1,
		Include: func(ev s2replay.Event) bool { return ev.Type == s2replay.EventDamage },
	}
	opts := analysis.AnalyzeOptions{CombatWindows: windows}
	return analysis.Analyze(p, opts, func(r *analysis.AnalysisRecord) error {
		if w := r.GetCombatWindow(); w != nil {
			fmt.Printf("ticks %d-%d: %d hits\n", w.StartTick, w.EndTick, w.DamageEvents)
		}
		return nil
	})
}
```

**Blood**, with `print` from the quick start:

```blood
/// damage_windows prints each run of damage without a pause of more than a second.
priv fn damage_windows(
    path: str,
) needs { std.sys.Fs, std.sys.Stdio } fails { s2replay.demo.file.Trouble } {
    let kinds = s2replay.events.Kinds.all()
    let damage = s2replay.events.Kinds.of([.Damage])
    let options = s2replay.analysis.WindowOptions { max_gap: 1.0, kinds: damage }
    let analyzer = s2replay.analysis.Analyzer.new(.Some(options))
    let demo = s2replay.demo.Demo.new(s2replay.events.mask_for(kinds))
    let events = s2replay.events.Extractor.new(kinds, analyzer)
    s2replay.demo.file.play(path, mut demo, mut events) { mut e => try print_windows(mut e.sink) }?

    // The end of the replay closes the last window.
    events.sink.finish()
    print_windows(mut events.sink)?
}

/// print_windows prints the windows that have closed and drops the records.
priv fn print_windows(
    mut a: s2replay.analysis.Analyzer,
) needs { std.sys.Stdio } fails { s2replay.demo.file.Trouble } {
    let text = ""
    for r in a.records {
        if r.record is .Some(.CombatWindow(w)) {
            text.push("ticks ${w.start_tick}-${w.end_tick}: ${w.damage_events} hits\n")
        }
    }
    a.records.clear()
    print(text)?
}
```

### Match timeline

A `MatchTimeline` captures the full match in a single protobuf message using the
same schema in Go and Blood.

**Go**

```go
// timeline reads a whole replay into one message, with ten track samples a second.
func timeline(p *s2replay.Parser) (*analysis.MatchTimeline, error) {
	return analysis.ReadMatchTimeline(p, analysis.TimelineOptions{TrackStepSeconds: 0.1})
}
```

**Blood**

```blood
/// timeline reads a whole replay into one message, with ten track samples a second.
priv fn timeline(
    path: str,
) -> s2replay.analysis.MatchTimeline needs { std.sys.Fs } fails { s2replay.demo.file.Trouble } {
    let demo = s2replay.demo.Demo.new(s2replay.analysis.timeline.Timeline.mask())
    let builder = s2replay.analysis.timeline.Timeline.new(0.1)
    let events = s2replay.events.Extractor.new(s2replay.analysis.timeline.Timeline.kinds(), builder)
    s2replay.demo.file.play(path, mut demo, mut events) { mut _ => .Ok(()) }?
    events.into_sink().finish()
}
```

### Entry points

The Go names are in `github.com/paralin/s2replay/analysis`. The Blood names are
in the `s2replay.analysis` packages.

| Purpose | Go | Blood |
| --- | --- | --- |
| Constant-memory streaming pass that emits a header, inventory intervals, modifier intervals, combat windows, and a quality summary | `Analyze(src, opts, emit)` | `Analyzer` |
| In-memory builders over a slice of events, with caller-owned combat window policy | `Build(events)`<br>`BuildCombatWindows(events, opts)` | None |
| Fixed-step `MatchTimeline` protobuf with hero tracks, hits, casts, purchases, objectives, map objects, troopers, melees, parries, stuns, and projectiles | `BuildMatchTimeline(p)`<br>`ReadMatchTimeline(p, opts)` | `timeline.Timeline` |
| Exact-tick hero, equipment, modifier, objective, and server-clock state with parser provenance | `ExtractRunbackFacts(demo, req)` | `runback.Facts` |
| Entity census at a specific tick, including heroes and non-player entities | `ExtractWorldCensus(parser, tick)` | `evidence.census` |
| Deterministic segment and teamfight evidence windows with participant correspondence checks | `ExtractReplaySegmentEvidence`<br>`ExtractTeamfightEvidence` | `evidence.Segment`<br>`evidence.Teamfight` |

From any other language, read the output of `s2replay analyze [--format
jsonl|pb]` (schema version `3`). Combat windows are opt-in. Pass `--combat-gap`
(in seconds) and optionally `--combat-events` (`damage`, `modifier`, `purchase`,
`entity_sample`).

## Command-line tools

Each command has a Go and a Blood implementation in the same directory:

| Command | Purpose |
| --- | --- |
| [`s2replay`](cmd/s2replay) | Parse headers and ticks (`parse`), export events (`emit`), and stream analysis (`analyze`). The Blood build adds `timeline`. |
| [`democlip`](cmd/democlip) | Cut tick ranges out of `PBDEMS2` demos and join them into a playable demo (`-o`, `--fingerprint`, `--strip-camera`, `--strip-usercmds`). |
| [`runback-facts`](cmd/runback-facts) | Extract exact-tick (`--tick`) or match-time (`--clock`) replay state as JSON. |
| [`demolayout`](cmd/demolayout) | Inspect container header offsets, full-packet ticks, and inner packet message histograms. |
| [`demomoments`](cmd/demomoments) | Scan for clip-worthy moments (kills, streaks, chat, parries, state changes). |

Go commands accept long flags with one or two dashes; Blood commands require
two. These examples work with both:

```sh
# Print world state at a specific tick or match clock time
runback-facts --demo match.dem --tick 63280
runback-facts --demo match.dem --clock 600

# Splice two tick ranges into a playable demo
democlip -o clip.dem --strip-camera match.dem:60000-60500 match.dem:120000-

# Compare send tables and classes; only matching demos can be spliced
democlip --fingerprint a.dem b.dem

# List demo commands and inner messages for a tick range
demolayout match.dem 100-120

# Scan for kills, streaks, chat, parries, and game-state changes
demomoments match.dem
```

The `timeline` subcommand is currently available only in the Blood build of
`s2replay`:

```sh
# Write the full match as one MatchTimeline message with hero tracks
s2replay timeline --track-step 0.1 match.dem > timeline.pb
```

## Blood library

The Blood library is experimental. It decodes only what each consumer requests
to lower memory use and per-tick allocations:

- **Selective decoding.** Send tables compile to flat slots. Entity classes,
  messages, string tables, and modifiers that the consumer does not request are
  skipped; requested classes are decoded in full.
- **Bounded memory.** Event streaming, interval analysis, and clip cutting run
  in bounded memory regardless of match length. Timeline memory grows only with
  the output size.
- **Capability-free core.** Core packages declare no system capabilities. Only
  `demo/file`, `clip/file`, and the CLI commands request filesystem or stdio
  access.

### Packages

| Layer | Responsibility |
| --- | --- |
| `protocol/` | Reflect-free Blood Protobuf codecs for Source 2 demo/net/user messages and `ReplayEvent` (`caps: []`). |
| `wire/` | Bit reader, Snappy block decompressor, Huffman field-path decoder, and Source 2 quantized float codecs (`caps: []`). |
| `demo/` | Streaming `PBDEMS2` container reader, string tables, sendtable compiler, flat-slot entity store, and selective class, message, and table masks (`caps: []`). `demo/names` holds schema identifiers; `demo/file` adds the `.Fs` adapter. |
| `events/` | Deadlock event attribution (damage, neutral camp damage, kills, abilities, purchases, modifiers, troopers, projectiles, match clock), with JSON Lines in `events/jsonl` (`caps: []`). |
| `analysis/` | Analysis record and `MatchTimeline` codecs, streaming interval analyzer, fixed-step `MatchTimeline` builder (`timeline`), exact-tick runback facts (`runback`), and world census and segment/teamfight evidence (`evidence`) (`caps: []`). |
| `clip/` | `PBDEMS2` tick-range cutter, demo joiner, fingerprint, and camera-stripper (`caps: []` core + thin `.Fs` adapter in `clip/file`). |
| `json/`, `digest/` | JSON writer and an unreviewed SHA-256 implementation for naming demo files. Do not use `digest` for secrets or signatures (`caps: []`). |
| `cmd/**` | Command-line tools (`s2replay`, `democlip`, `demolayout`, `demomoments`, `runback-facts`) built on `blood-cli`. |

### Differences from the Go library

- **Position samples.** The Go library also reads particle message 145 as a hero
  position. The Blood library ignores it and omits those spurious samples.
- **Kill streaks.** A streak on a pawn with no known player reports
  `player_slot` as `-1`.
- **Numbers.** Non-finite floats outside entity samples are written as `0` so
  output stays valid JSON.
- **Runback facts.** Open modifiers are sorted by start tick, then subclass.
- **Clips.** `democlip` rejects empty tick ranges and writes the output file
  only after the entire clip succeeds.
- **Moments.** `demomoments` measures parry distance at the parry's own tick.
- **Flags.** Long flags require two dashes.

## Development

| Task | Go | Blood |
| --- | --- | --- |
| Check | `make verify` (parser source digest, tests, and `go vet`) | `blood check` |
| Lint | `make lint` | `blood lint` |
| Test | `make test` | `blood test` |
| Regenerate from `.proto` | `make gen` | `make genblood` |

Run all commands from the repository root. The `.proto` files in
[`protocol`](protocol) and [`analysis`](analysis) are the single source of truth
for both the Go and Blood codecs. `make gen` pulls Deadlock schemas from the
pinned `generator/Protobufs` submodule and regenerates `dispatch_generated.go`.
Do not edit generated files by hand. See [CONTRIBUTING.md](CONTRIBUTING.md) for
commit conventions and digest update instructions.

## License

MIT. See [LICENSE](LICENSE).
