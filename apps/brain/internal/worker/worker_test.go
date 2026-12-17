package worker

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeJob ignores the runtime it is handed, which is what makes these tests
// cheap: everything the registry decides — ordering, duplicate detection, how
// a failure is reported — happens before any workflow is declared.
type fakeJob struct {
	name      string
	schedules []string
	err       error

	registered bool
	order      *[]string
}

func (j *fakeJob) Name() string { return j.name }

func (j *fakeJob) Register(dbos.Context) ([]dbos.ScheduleSpec, error) {
	j.registered = true
	if j.order != nil {
		*j.order = append(*j.order, j.name)
	}
	if j.err != nil {
		return nil, j.err
	}

	specs := make([]dbos.ScheduleSpec, 0, len(j.schedules))
	for _, name := range j.schedules {
		specs = append(specs, dbos.ScheduleSpec{ScheduleName: name})
	}
	return specs, nil
}

// A worker with nothing to do is a wiring mistake that presents as a perfectly
// healthy process — it starts, logs nothing alarming, and erases nothing. The
// refusal happens before the durable runtime is touched, which is also what
// makes it testable without a database.
func TestAWorkerWithNoJobsRefusesToRun(t *testing.T) {
	t.Parallel()

	err := New("postgres://nowhere/does-not-exist", discardLogger()).Run(t.Context())
	if err == nil {
		t.Fatal("Run accepted a worker with no jobs")
	}
	if !strings.Contains(err.Error(), "no jobs") {
		t.Errorf("err = %v, want it to say the worker has no jobs", err)
	}
}

func TestRegisterCollectsEverySchedule(t *testing.T) {
	t.Parallel()

	first := &fakeJob{name: "reaper.sweep", schedules: []string{"reaper-sweep"}}
	second := &fakeJob{name: "runtime.agents", schedules: []string{"expiry", "cleanup"}}

	w := New("", discardLogger(), first, second)
	specs, err := w.register(nil)
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	if len(specs) != 3 {
		t.Fatalf("register returned %d schedules, want 3", len(specs))
	}
	if !first.registered || !second.registered {
		t.Error("a job was not registered, so its workflows would never exist")
	}
}

// Two jobs claiming one schedule name is silent otherwise: ApplySchedules
// takes the last spec for a given name, so the loser registers its workflow,
// logs a clean startup, and simply never fires. The same shape as two
// attachments sharing a ref.
func TestTwoJobsCannotClaimTheSameSchedule(t *testing.T) {
	t.Parallel()

	w := New("", discardLogger(),
		&fakeJob{name: "reaper.sweep", schedules: []string{"nightly"}},
		&fakeJob{name: "runtime.agents", schedules: []string{"nightly"}},
	)

	_, err := w.register(nil)
	if err == nil {
		t.Fatal("register accepted two jobs claiming one schedule name")
	}

	// Both claimants, because knowing there is a clash without knowing who is
	// in it means reading every job to find out.
	for _, want := range []string{"reaper.sweep", "runtime.agents", "nightly"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the clash error does not name %q: %v", want, err)
		}
	}
}

// One job may hold several schedules, and a clash inside one job is still a
// clash. The obvious implementation dedupes only across jobs.
func TestOneJobCannotClaimTheSameScheduleTwice(t *testing.T) {
	t.Parallel()

	w := New("", discardLogger(),
		&fakeJob{name: "reaper.sweep", schedules: []string{"nightly", "nightly"}},
	)

	if _, err := w.register(nil); err == nil {
		t.Fatal("register accepted one job claiming the same schedule twice")
	}
}

// A job that cannot register is a startup failure, and the error has to say
// which one. A worker will eventually hold several, and "register failed" sends
// whoever is on call to read all of them.
func TestARegistrationFailureNamesItsJob(t *testing.T) {
	t.Parallel()

	boom := errors.New("no effects configured")
	w := New("", discardLogger(),
		&fakeJob{name: "reaper.sweep"},
		&fakeJob{name: "runtime.agents", err: boom},
	)

	_, err := w.register(nil)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap the job's own error", err)
	}
	if !strings.Contains(err.Error(), "runtime.agents") {
		t.Errorf("the error does not name the failing job: %v", err)
	}
}

// Registration order is the order the jobs were given in. Nothing depends on
// it today; a map would silently make it random the moment something does.
func TestJobsRegisterInTheOrderTheyWereGiven(t *testing.T) {
	t.Parallel()

	var order []string
	w := New("", discardLogger(),
		&fakeJob{name: "first", order: &order},
		&fakeJob{name: "second", order: &order},
		&fakeJob{name: "third", order: &order},
	)

	if _, err := w.register(nil); err != nil {
		t.Fatalf("register: %v", err)
	}

	want := []string{"first", "second", "third"}
	if len(order) != len(want) {
		t.Fatalf("registered %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("registered %v, want %v", order, want)
		}
	}
}

// A job that asks for nothing periodic is legitimate — an event-driven one
// will — and it must not be mistaken for a failure or trip the clash check.
func TestAJobMayRegisterNoSchedules(t *testing.T) {
	t.Parallel()

	w := New("", discardLogger(),
		&fakeJob{name: "runtime.agents"},
		&fakeJob{name: "reaper.sweep", schedules: []string{"reaper-sweep"}},
	)

	specs, err := w.register(nil)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if len(specs) != 1 {
		t.Errorf("register returned %d schedules, want 1", len(specs))
	}
}

// Two workers sharing an executor id re-run each other's runs: DBOS
// re-queues every pending workflow carrying its own id when it launches, and
// a probe watched a second worker do it to a run the first was still running.
func TestEveryWorkerProcessHasItsOwnExecutorID(t *testing.T) {
	host, err := os.Hostname()
	if err != nil {
		t.Skipf("no hostname to compare against: %v", err)
	}

	first, second := executorID(), executorID()

	if first == second {
		t.Errorf("two calls both gave %q, so two workers would share an id", first)
	}
	for _, id := range []string{first, second} {
		if !strings.HasPrefix(id, host+"-") || len(id) <= len(host)+1 {
			t.Errorf("executor id %q does not name this host (%q) and a suffix", id, host)
		}
	}
}

// The reaper's and the graph drain's schedules are stored under this name.
// A different one leaves them pointing at an application nothing runs, and
// the API's client would enqueue runs no worker dequeues.
func TestTheAPIAndTheWorkerActForOneApplication(t *testing.T) {
	if AppName != "openarity-brain" {
		t.Errorf("AppName = %q; the schedules already stored are under openarity-brain", AppName)
	}
}

// executorID can be right and still never reach DBOS. Run builds its config
// through this method, so this is the wiring, read without a database.
func TestTheWorkerHandsDBOSItsOwnExecutorID(t *testing.T) {
	w := New("postgres://brain@db.internal/brain", discardLogger(), &fakeJob{name: "reaper"})

	first, second := w.config(), w.config()

	if first.ExecutorID == "" {
		t.Fatal("the config carries no executor id, so DBOS falls back to its shared default, local")
	}
	if first.ExecutorID == second.ExecutorID {
		t.Errorf("two configs share the executor id %q", first.ExecutorID)
	}
	if first.AppName != AppName {
		t.Errorf("AppName = %q, want %q", first.AppName, AppName)
	}
	if first.DatabaseURL != "postgres://brain@db.internal/brain" {
		t.Errorf("DatabaseURL = %q, want the DSN the worker was given", first.DatabaseURL)
	}
}

// A worker dequeues only its own version's workflows, so the version must
// outlive a build: DBOS's default, a hash of the binary, strands every run a
// deploy stopped.
func TestTheWorkerKeepsOneVersionAcrossBuilds(t *testing.T) {
	c := New("postgres://brain@db.internal/brain", discardLogger(), &fakeJob{name: "reaper"}).config()
	if appVersion == "" {
		t.Fatal("appVersion is empty, so DBOS falls back to a hash of the binary")
	}
	if c.ApplicationVersion != appVersion {
		t.Errorf("ApplicationVersion = %q, want the fixed %q", c.ApplicationVersion, appVersion)
	}
}

// drainingJob is a fakeJob with work of its own, drained once.
type drainingJob struct {
	fakeJob
	stopped bool
	within  time.Duration
	done    bool
}

func (j *drainingJob) Drain(within time.Duration) bool {
	j.within = within
	j.done = true
	return j.stopped
}

// Every job with work of its own is drained, given what is left of the one
// deadline, and one that does not stop in time is said by name; a job with
// none is left alone.
func TestEveryDrainerIsDrainedAndASlowOneNamed(t *testing.T) {
	var logged strings.Builder
	quick := &drainingJob{fakeJob: fakeJob{name: "quick"}, stopped: true}
	slow := &drainingJob{fakeJob: fakeJob{name: "slow"}}
	plain := &fakeJob{name: "plain"}
	w := New("", slog.New(slog.NewTextHandler(&logged, nil)), quick, plain, slow)

	w.drain(time.Now().Add(time.Second))

	for _, j := range []*drainingJob{quick, slow} {
		if !j.done || j.within > time.Second || j.within < 500*time.Millisecond {
			t.Errorf("%s drained %v within %v, want drained within what is left of 1s", j.name, j.done, j.within)
		}
	}
	// A deadline already past gives nothing more, never a grace of its own.
	late := &drainingJob{fakeJob: fakeJob{name: "late"}, stopped: true}
	New("", discardLogger(), late).drain(time.Now().Add(-time.Second))
	if !late.done || late.within != 0 {
		t.Errorf("past the deadline: drained %v within %v, want within 0", late.done, late.within)
	}
	if got := logged.String(); !strings.Contains(got, "job=slow") || strings.Contains(got, "job=quick") {
		t.Errorf("logged %q, want only the slow job named", got)
	}
}
