package s2replay

// This file prints what the Go parser reads from a demo in the format of
// cmd/demosum, so that the two can be compared. Copy it into the root of a
// checkout of s2replay and run
//
//	DEMO=/path/to/match.dem go test -run TestDemosum -v .

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"testing"
	"time"
)

const (
	demosumSeed  = 14695981039346656037
	demosumPrime = 1099511628211
)

func demosumMix(h, word uint64) uint64 { return (h ^ word) * demosumPrime }

func demosumBytes(h uint64, b []byte) uint64 {
	h = demosumMix(h, uint64(len(b)))
	for _, x := range b {
		h = demosumMix(h, uint64(x))
	}
	return h
}

// demosumWalk adds the checksum of every value of a level to sum.
func demosumWalk(s *fieldState, base uint64, sum, values *uint64) {
	number := func(base uint64, lane int, bits uint64, tick uint32) {
		*sum += demosumMix(demosumMix(demosumMix(base, uint64(lane)), bits), uint64(tick))
		*values++
	}
	for i := range s.slots {
		slot := &s.slots[i]
		at := demosumMix(base, uint64(i))
		if slot.set {
			switch v := slot.value.(type) {
			case bool:
				var b uint64
				if v {
					b = 1
				}
				number(at, 0, b, slot.tick)
			case uint32:
				number(at, 0, uint64(v), slot.tick)
			case int32:
				number(at, 0, uint64(int64(v)), slot.tick)
			case uint64:
				number(at, 0, v, slot.tick)
			case float32:
				number(at, 0, uint64(math.Float32bits(v)), slot.tick)
			case []float32:
				for lane, x := range v {
					number(at, lane, uint64(math.Float32bits(x)), slot.tick)
				}
			case string:
				*sum += demosumMix(demosumBytes(at, []byte(v)), uint64(slot.tick))
				*values++
			case []byte:
				*sum += demosumMix(demosumBytes(at, v), uint64(slot.tick))
				*values++
			default:
				panic(fmt.Sprintf("value %T", v))
			}
		}
		if slot.child != nil {
			demosumWalk(slot.child, at, sum, values)
		}
	}
}

func demosumState(p *Parser) {
	var sum, values uint64
	for index, e := range p.entities {
		var active uint64
		if e.active {
			active = 1
		}
		base := demosumMix(demosumMix(demosumMix(demosumMix(demosumSeed, uint64(index)), uint64(e.class.id)), uint64(e.serial)), active)
		sum += base
		demosumWalk(e.state, base, &sum, &values)
	}
	fmt.Printf("state %d %d %d\n", p.clock.Tick(), values, sum)
}

func TestDemosum(t *testing.T) {
	// Without a demo there is nothing to print.
	path := os.Getenv("DEMO")
	if path == "" {
		t.Skip("set DEMO to a demo")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p, err := NewParserFromReader(context.Background(), bufio.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}

	// COUNT leaves out the checksums, to compare the time of reading alone.
	hashing := os.Getenv("COUNT") == ""
	start := time.Now()
	commands, messages := map[int]int{}, map[int]int{}
	var modifiers [3]int
	var modifierSum uint64
	for {
		cmd, err := p.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := p.queueCommandMessages(cmd); err != nil {
			t.Fatal(err)
		}
		commands[int(cmd.Kind)]++
		for _, m := range p.pending {
			if m.err != nil {
				t.Fatal(m.err)
			}
			messages[int(m.Kind)]++
		}
		for _, m := range p.pendingModifiers {
			at := map[ModifierTransition]int{ModifierAdd: 0, ModifierRefresh: 1, ModifierRemove: 2}[m.Transition]
			modifiers[at]++
			if hashing {
				modifierSum += demosumBytes(demosumMix(demosumMix(demosumSeed, uint64(m.TableIndex)), uint64(at)), m.PayloadProto)
			}
		}
		p.pending, p.pendingModifiers, p.pendingSamples, p.pendingEvents = p.pending[:0], p.pendingModifiers[:0], p.pendingSamples[:0], p.pendingEvents[:0]
		if hashing && int(cmd.Kind) == 13 {
			demosumState(p)
		}
	}
	elapsed := time.Since(start)
	if hashing {
		demosumState(p)
	}

	// Print the counts in the order of cmd/demosum.
	printCounts := func(name string, counts map[int]int) {
		var kinds []int
		for k := range counts {
			kinds = append(kinds, k)
		}
		sort.Ints(kinds)
		for _, k := range kinds {
			fmt.Printf("%s %d %d\n", name, k, counts[k])
		}
	}
	printCounts("command", commands)
	printCounts("message", messages)
	fmt.Printf("entities %d %d %d %d\n", p.entityCreates, p.entityUpdates, p.entityLeaves-p.entityDeletes, p.entityDeletes)
	fmt.Printf("modifiers %d %d %d %d\n", modifiers[0], modifiers[1], modifiers[2], modifierSum)
	game, name := p.ServerWorld()
	fmt.Printf("map %s %s interval %v errors %v elapsed %v\n", name, game, p.clock.TickInterval(), p.entityStateErrors, elapsed)
}
