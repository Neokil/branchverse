package preview

import (
	"slices"
	"sync"
	"testing"
	"time"
)

// journal records what the tasks of a test did.
type journal struct {
	mu      sync.Mutex
	entries []string
}

func (j *journal) add(entry string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = append(j.entries, entry)
}

// blocked returns a task that signals its start and then waits to be released.
func blocked() (task func(), started, release chan struct{}) {
	started, release = make(chan struct{}), make(chan struct{})
	return func() { close(started); <-release }, started, release
}

func await(t *testing.T, signal <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for " + what)
	}
}

func TestQueueRunsOneTaskPerNameAndKeepsTheNewest(t *testing.T) {
	q := newQueue(4)
	var done journal
	first, started, release := blocked()
	q.add("a", first)
	await(t, started, "the first task")

	q.add("a", func() { done.add("second") })
	q.add("a", func() { done.add("third") })

	// Another name is not held back.
	other := make(chan struct{})
	q.add("b", func() { close(other) })
	await(t, other, "the other name")

	done.add("released")
	close(release)
	q.close()
	if want := []string{"released", "third"}; !slices.Equal(done.entries, want) {
		t.Errorf("entries = %v, want %v", done.entries, want)
	}
}

func TestQueueLimitsParallelTasks(t *testing.T) {
	q := newQueue(1)
	first, started, release := blocked()
	q.add("a", first)
	await(t, started, "the first task")

	second := make(chan struct{})
	q.add("b", func() { close(second) })
	select {
	case <-second:
		t.Fatal("two tasks ran at once")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	await(t, second, "the second task")
	q.close()
}

func TestQueueAddsToIdleNamesOnly(t *testing.T) {
	q := newQueue(4)
	var done journal
	first, started, release := blocked()
	q.add("a", first)
	await(t, started, "the first task")

	// Nothing waits behind the running task, so the first of these is taken.
	q.addIfIdle("a", func() { done.add("second") })
	q.addIfIdle("a", func() { done.add("third") })

	close(release)
	q.close()
	q.addIfIdle("a", func() { done.add("late") })
	if want := []string{"second"}; !slices.Equal(done.entries, want) {
		t.Errorf("entries = %v, want %v", done.entries, want)
	}
}

func TestClosedQueueFinishesAcceptedTasksOnly(t *testing.T) {
	q := newQueue(1)
	var done journal
	q.add("a", func() { done.add("accepted") })
	q.close()
	q.add("a", func() { done.add("late") })
	q.close()
	if want := []string{"accepted"}; !slices.Equal(done.entries, want) {
		t.Errorf("entries = %v, want %v", done.entries, want)
	}
}
