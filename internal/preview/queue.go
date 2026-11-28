package preview

import "sync"

// queue runs tasks in the background: those of one name one after another, and
// a limited number at a time. A task that has not started is replaced by the
// next one of its name, so only the newest state is applied.
type queue struct {
	slots   chan struct{}
	workers sync.WaitGroup

	mu sync.Mutex
	// waiting has an entry for every name with a worker. The entry is nil while
	// there is nothing further to do.
	waiting map[string]func()
	closed  bool
}

func newQueue(limit int) *queue {
	return &queue{slots: make(chan struct{}, limit), waiting: map[string]func(){}}
}

// add schedules a task. It does nothing once the queue is closed.
func (q *queue) add(name string, task func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.schedule(name, task)
}

// addIfIdle schedules a task unless another one of its name is already waiting.
func (q *queue) addIfIdle(name string, task func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.waiting[name] == nil {
		q.schedule(name, task)
	}
}

// schedule must be called with mu held.
func (q *queue) schedule(name string, task func()) {
	if q.closed {
		return
	}
	_, working := q.waiting[name]
	q.waiting[name] = task
	if !working {
		q.workers.Go(func() { q.work(name) })
	}
}

// close accepts no further tasks and waits for the accepted ones.
func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.workers.Wait()
}

func (q *queue) work(name string) {
	for {
		// The task is taken only now, so it can be replaced while it waits.
		q.slots <- struct{}{}
		task := q.take(name)
		if task != nil {
			task()
		}
		<-q.slots
		if task == nil {
			return
		}
	}
}

// take returns the next task of a name, or nil after releasing the name.
func (q *queue) take(name string) func() {
	q.mu.Lock()
	defer q.mu.Unlock()
	task := q.waiting[name]
	if task == nil {
		delete(q.waiting, name)
	} else {
		q.waiting[name] = nil
	}
	return task
}
