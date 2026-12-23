package agentd

// launchQueue bounds pending launcher work without blocking SDK dispatch or
// creating a goroutine per request. A disconnected service drops queued work.
type launchQueue struct {
	done    <-chan struct{}
	pending chan func()
}

func newLaunchQueue(done <-chan struct{}) *launchQueue {
	q := &launchQueue{done: done, pending: make(chan func(), 16)}
	go func() {
		for {
			select {
			case <-done:
				return
			case run := <-q.pending:
				select {
				case <-done:
					return
				default:
					run()
				}
			}
		}
	}()
	return q
}

func (q *launchQueue) submit(run func()) bool {
	select {
	case <-q.done:
		return false
	default:
	}
	select {
	case <-q.done:
		return false
	case q.pending <- run:
		return true
	default:
		return false
	}
}
