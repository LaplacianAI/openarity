package session

// order is what came after what. Each stop, and each time that something they said got
// lost, begins a new time. What the person says or decides has the number of the time it
// is done in, and a run goes by the newest of that which is with it. So it is known who
// may go on after they stopped everything, and who has yet to hear that something got lost.
type order struct {
	now  int // the number of this time
	with int // of the newest that is with somebody
	any  int // of the newest that is with nobody knows whom: it may be with each
	stop int // the time that began as they stopped everything last
	quit int // the time that began as they quit the app last
	lost int // the time that began as it was known last that something they said reached nobody

	said     map[string]int // of each thing they said here, by its message
	answered map[string]int // when they answered a request here, until the chat says so

	// Of each run, until it is over:
	cut  map[string]bool     // whether they quit the app while it was at work
	by   map[string]int      // the newest that reached it
	took map[string][]string // the messages it read
	as   map[string]int      // the newest that was with somebody as it began
}

func newOrder() *order {
	return &order{said: map[string]int{}, answered: map[string]int{}, cut: map[string]bool{}, by: map[string]int{}, took: map[string][]string{}, as: map[string]int{}}
}

// stops is that they stop everything.
func (o *order) stops() {
	o.now++
	o.stop = o.now
}

// quits is that they quit the app. What they said before that is over with it, and these runs are held, which were at
// work. No other is: it begins by itself.
func (o *order) quits(runs []string) {
	o.now++
	o.quit = o.now
	for _, run := range runs {
		o.cut[run] = true
	}
}

// ended is whether what was said at a time is over, by a stop or as they quit.
func (o *order) ended(number int) bool { return number < max(o.stop, o.quit) }

// loses is that it is known that something they said got lost.
func (o *order) loses() {
	o.now++
	o.lost = o.now
}

// reaches is that something is with a run.
func (o *order) reaches(run string, number int) { o.by[run] = max(o.by[run], number) }

// takes is that a run read messages: those it is to begin with before it begins.
func (o *order) takes(run string, messages []string) { o.took[run] = append(o.took[run], messages...) }

// begins is that a run begins.
func (o *order) begins(run string) { o.as[run] = o.with }

// over is that nothing more comes of a run.
func (o *order) over(run string) {
	delete(o.cut, run)
	delete(o.by, run)
	delete(o.took, run)
	delete(o.as, run)
}

// goes is the newest that a run goes by. One that waited for its turn has what it took,
// whatever has reached others since. One that took nothing they said here began by itself,
// and may go by all that was with somebody by then.
func (o *order) goes(run string) int {
	newest, theirs := o.by[run], false
	for _, m := range o.took[run] {
		if n, said := o.said[m]; said {
			newest, theirs = max(newest, n), true
		}
	}
	if theirs {
		return newest
	}
	return max(newest, o.as[run])
}

// holds is whether a run still goes by something from before they stopped everything, or quit the app in the middle of it.
func (o *order) holds(run string) bool {
	return o.stopped(run) || o.cut[run] && max(o.goes(run), o.any) < o.quit
}

// stopped is whether it is held for a stop, which is the one that they hear of.
func (o *order) stopped(run string) bool { return max(o.goes(run), o.any) < o.stop }

// misses is whether a run goes by something from before it was known that words got lost.
func (o *order) misses(run string) bool { return o.goes(run) < o.lost }
