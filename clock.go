package s2replay

// DefaultTickInterval is the seconds-per-tick used until the server's
// CSVCMsg_ServerInfo tick_interval is decoded from the packet stream. Source 2
// servers record at 1/64 s by default; SetInterval overwrites this with the
// exact value once message dispatch is in place.
const DefaultTickInterval = 1.0 / 64.0

// Clock converts demo ticks to game-time seconds. The interval starts at
// DefaultTickInterval and is replaced by the exact server value when known;
// callers read GameTime and never depend on the placeholder interval.
type Clock struct {
	tick                 uint32
	interval             float64
	exact                bool
	serverTick           uint32
	serverTickSource     uint32
	serverTickKnown      bool
	serverStartTick      int32
	serverStartTickKnown bool
}

func newClock() *Clock { return &Clock{interval: DefaultTickInterval} }

// Tick returns the most recent real demo tick.
func (c *Clock) Tick() uint32 { return c.tick }

// TickInterval returns the current seconds-per-tick.
func (c *Clock) TickInterval() float64 { return c.interval }

// TickIntervalKnown reports whether ServerInfo provided the exact interval.
func (c *Clock) TickIntervalKnown() bool { return c.exact }

// GameTime returns the current tick expressed in seconds.
func (c *Clock) GameTime() float64 { return float64(c.tick) * c.interval }

// setTick advances the clock to tick t.
func (c *Clock) setTick(t uint32) { c.tick = t }

// SetInterval replaces the seconds-per-tick with the exact server value.
func (c *Clock) SetInterval(seconds float64) {
	if seconds > 0 {
		c.interval = seconds
		c.exact = true
	}
}

// ServerStartTick returns the server start tick from CDemoFileHeader.
func (c *Clock) ServerStartTick() (int32, bool) {
	return c.serverStartTick, c.serverStartTickKnown
}

// SetServerStartTick records the server start tick from CDemoFileHeader.
func (c *Clock) SetServerStartTick(tick int32) {
	c.serverStartTick = tick
	c.serverStartTickKnown = true
}

// UnpausedGameTick returns frame_tick + server_start_tick - total_paused_ticks.
func UnpausedGameTick(frameTick uint32, serverStartTick int32, totalPausedTicks uint32) int64 {
	return int64(frameTick) + int64(serverStartTick) - int64(totalPausedTicks)
}

// ServerTick returns the last observed network tick and its enclosing demo tick.
// It is absent until a CNETMsg_Tick with an explicit tick is decoded outside
// signon. No header offset, extrapolation, or demo-clock value is substituted.
func (c *Clock) ServerTick() (tick, sourceDemoTick uint32, known bool) {
	return c.serverTick, c.serverTickSource, c.serverTickKnown
}

func (c *Clock) observeServerTick(tick, sourceDemoTick uint32) {
	if sourceDemoTick == ^uint32(0) {
		return
	}
	c.serverTick, c.serverTickSource, c.serverTickKnown = tick, sourceDemoTick, true
}
