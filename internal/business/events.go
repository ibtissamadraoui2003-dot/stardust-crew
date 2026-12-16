package business

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"stardust/internal/dao"
	"stardust/internal/models"
)

// EventLogger écrit les évènements de jeu dans MongoDB de façon ASYNCHRONE et
// PAR LOTS : la boucle de jeu dépose les évènements dans un canal (sans jamais
// attendre la base), et une goroutine les insère par paquets (InsertMany)
// toutes les 500 ms ou dès que 256 évènements sont en attente.
type EventLogger struct {
	dao dao.EventDAO
	ch  chan models.Event
	wg  sync.WaitGroup

	mu     sync.RWMutex
	closed bool

	Logged  atomic.Int64 // évènements enregistrés
	Dropped atomic.Int64 // évènements perdus (canal plein)
	Failed  atomic.Int64 // évènements dont l'insertion a échoué
}

// NewEventLogger démarre le journal.
func NewEventLogger(d dao.EventDAO) *EventLogger {
	l := &EventLogger{dao: d, ch: make(chan models.Event, 8192)}
	l.wg.Add(1)
	go l.run()
	return l
}

// Log ajoute un évènement (non bloquant).
func (l *EventLogger) Log(e models.Event) {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.closed {
		return
	}
	select {
	case l.ch <- e:
	default:
		l.Dropped.Add(1)
	}
}

func (l *EventLogger) run() {
	defer l.wg.Done()
	batch := make([]models.Event, 0, 256)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var lastErrLog time.Time

	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := l.dao.InsertEvents(ctx, batch)
		cancel()
		if err != nil {
			l.Failed.Add(int64(len(batch)))
			if time.Since(lastErrLog) > 30*time.Second {
				log.Printf("[mongo] %d évènement(s) non enregistré(s) : %v", len(batch), err)
				lastErrLog = time.Now()
			}
		} else {
			l.Logged.Add(int64(len(batch)))
		}
		batch = batch[:0]
	}

	for {
		select {
		case e, ok := <-l.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, e)
			if len(batch) >= 256 {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// Close vide le canal dans la base puis arrête le journal.
func (l *EventLogger) Close() {
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		close(l.ch)
	}
	l.mu.Unlock()
	l.wg.Wait()
}
