package session

// order is what came after what. Each stop, and each time that something they said got
// lost, begins a new time. What the person says or decides has the number of the time it
// is done in, and a run goes by the newest of that which is with it. One that began by
// itself may go by whatever was with somebody by then. So it is known who may go on after
// they stopped everything, and who has yet to hear that something got lost.
type order struct {
	now  int // the number of this time
	with int // of the newest that is with somebody
	any  int // of the newest that is with nobody knows whom: it may be with each
	stop int // the time that began as they stopped everything last
	lost int // the time that began as it was known last that something they said reached nobody

	by       map[string]int // the newest that is with each run, until it is over
	answered map[string]int // when they answered a request here, until the chat says so
}

func newOrder() *order { return &order{by: map[string]int{}, answered: map[string]int{}} }

// stops is that they stop everything.
func (o *order) stops() {
	o.now++
	o.stop = o.now
}

// loses is that it is known that something they said got lost.
func (o *order) loses() {
	o.now++
	o.lost = o.now
}

// reaches is that something is with a run.
func (o *order) reaches(run string, number int) { o.by[run] = max(o.by[run], number) }

// holds is whether a run still goes by something from before they stopped everything.
func (o *order) holds(run string) bool { return max(o.by[run], o.any) < o.stop }

// misses is whether a run goes by something from before it was known that words got lost.
func (o *order) misses(run string) bool { return o.by[run] < o.lost }
