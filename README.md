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

**s2replay** decodes [Source 2] (`PBDEMS2`) replay files and turns them into a
typed, attributed event stream for [Deadlock]. It reads `.dem` files one command
at a time, decodes network and Citadel user messages, and tracks entity and
active-modifier state. Libraries and command-line tools on top of it export
events, analyze matches, build timelines and cut clips.

The repository holds two implementations side by side, one in Go and one in
[Blood]. They share one set of `.proto` schemas, the command names and the
output formats. The Go library is the stable one, and the Blood library is
experimental.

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

In Go, you pull events from the parser. In Blood, the demo pushes them to a
sink, and each signature lists the system access that the function needs.
`stream` needs files and standard output. `on_event` lists nothing, so a sink
can't open a file or print.

To read less of the replay in Blood, ask for fewer kinds of events. The demo
then skips the messages, entity classes and modifiers that those kinds don't
use:

```blood
let kinds = s2replay.events.Kinds.of([.Damage, .Purchase])
```

## Getting started

### Add the library

**Go** 1.25 or later:

```sh
go get github.com/paralin/s2replay
```

**Blood** v0.0.19 or later. Run this in your package, with the commit you want
to pin. The quick start needs these two dependencies, and only the first may
open files:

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

`package.lock` pins the packages of Blood v0.0.19. With a later compiler, run
`blood pkg update` once before you build.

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

**Blood is 3.1x to 8.5x faster than Go here, and its peak memory is 2.3x to 150x
lower.** We measured both on a 340 MB Deadlock replay (match `147391792`,
1,994,852 events) on Linux x86-64, producing byte-identical event and timeline
output:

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

## Why s2replay

- **Streaming by default.** Both parsers read one outer demo command at a time,
  and both analyzers emit records as intervals close, so `emit` and `analyze`
  use bounded memory for any length of match.
- **Reflect-free protobufs.** The Go bindings in [`protocol`](protocol) use
  [protobuf-go-lite], and the Blood codecs beside them are generated from the
  same `.proto` files.
- **Minimal dependencies.** The Go library is pure Go with a small dependency
  tree of Snappy decompression, `protobuf-go-lite`, and EasyJSON. The Blood
  library uses only Blood's own packages, and its commands add [blood-cli].
- **Deterministic and replay-local.** Every output is derived strictly from the
  `.dem` bytes. In Go, `identity.go` tracks a verified digest of the parser and
  analysis source for reproducible extraction.

[protobuf-go-lite]: https://github.com/aperturerobotics/protobuf-go-lite
[blood-cli]: https://github.com/aperturerobotics/blood-cli

> **Deadlock first.** The current release targets Deadlock (Citadel) replays.
> The event stream is at schema version `1` and the streaming analysis output is
> at schema version `3`.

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

The [`analysis`](analysis) packages derive replay-local timelines, snapshots,
and evidence from parsed events. They use only the replay itself, with no
external API calls, static item catalogs, or hard-coded fight heuristics.

### Combat windows

You choose which events count and how long a pause ends a window. Both analyzers
hand over each window as soon as it closes.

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

A `MatchTimeline` is one protobuf message for the whole match, with the same
schema in both languages.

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
jsonl|pb]` (schema version `3`). Combat windows are opt-in: pass `--combat-gap`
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

The Go commands take long flags with one dash or two, and the Blood commands
take two. These examples work with both:

```sh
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

Only the Blood `s2replay` writes a timeline from the command line:

```sh
# Write the whole match as one MatchTimeline message, with a track of each hero
s2replay timeline --track-step 0.1 match.dem > timeline.pb
```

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

### Packages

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

## Development

| Task | Go | Blood |
| --- | --- | --- |
| Check | `make verify` (parser source digest, tests, and `go vet`) | `blood check` |
| Lint | `make lint` | `blood lint` |
| Test | `make test` | `blood test` |
| Regenerate from `.proto` | `make gen` | `make genblood` |

Run them from the repository root. The `.proto` files in [`protocol`](protocol)
and [`analysis`](analysis) are the only copies, and both the Go and the Blood
codecs beside them come from there. `make gen` takes the Deadlock schemas from
the pinned `generator/Protobufs` submodule and also regenerates
`dispatch_generated.go`. Never edit a generated file by hand. See
[CONTRIBUTING.md](CONTRIBUTING.md) for commit conventions and digest update
instructions.

## License

MIT. See [LICENSE](LICENSE).
