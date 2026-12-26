package display

import (
	"fmt"
	"os"
	"sync"
	"time"

	"golang.org/x/term"
)

var frames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type Spinner struct {
	mu            sync.Mutex
	msg           string
	active, isTTY bool
	stop, done    chan struct{}
}

// New creates a spinner. Animation auto-disables on non-TTY stderr.
func New() *Spinner {
	return &Spinner{
		isTTY: term.IsTerminal(int(os.Stderr.Fd())),
	}
}

func (s *Spinner) Start(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active {
		return
	}
	s.active = true
	s.setMessage(msg)
	if s.isTTY {
		s.stop, s.done = make(chan struct{}), make(chan struct{})
		go s.run()
	}
}

func (s *Spinner) setMessage(msg string) {
	s.msg = msg
	if !s.isTTY {
		PrintSuccess(msg)
	}
}

func (s *Spinner) Update(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active {
		s.setMessage(msg)
	}
}

func (s *Spinner) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active && s.isTTY {
		close(s.stop)
		<-s.done
		fmt.Fprint(os.Stderr, "\r\033[K")
	}
	s.active = false
}

func (s *Spinner) StopWithMessage(msg string) {
	s.Stop()
	PrintSuccess(msg)
}

func (s *Spinner) run() {
	defer close(s.done)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()

	i := 0
	for {
		select {
		case <-s.stop:
			return
		case <-tick.C:
			// Stop waits with the lock held. Skip this frame if busy.
			if !s.mu.TryLock() {
				continue
			}
			msg := s.msg
			s.mu.Unlock()
			fmt.Fprintf(os.Stderr, "\r\033[K%s %s", frames[i%len(frames)], msg)
			i++
		}
	}
}
