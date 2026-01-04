package scheduler

import (
	"fmt"
	"log"
	"sync"

	"github.com/robfig/cron/v3"
)

// Scheduler manages multiple schedules
type Scheduler struct {
	mu       sync.Mutex
	cron     *cron.Cron
	entryIDs map[string]cron.EntryID
}

// New creates a new scheduler instance
func New() *Scheduler {
	c := cron.New()
	c.Start()
	return &Scheduler{
		cron:     c,
		entryIDs: make(map[string]cron.EntryID),
	}
}

// AddSchedule adds a new job to be run based on the cron expression
func (s *Scheduler) AddSchedule(name string, cronExpr string, task func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.entryIDs[name]; exists {
		return fmt.Errorf("job with name '%s' already exists", name)
	}

	id, err := s.cron.AddFunc(cronExpr, task)
	if err != nil {
		return fmt.Errorf("invalid cron expression '%s': %v", cronExpr, err)
	}

	s.entryIDs[name] = id
	log.Printf("Added schedule '%s' with cron '%s'", name, cronExpr)

	return nil
}

// StopSchedule stops and removes a schedule
func (s *Scheduler) StopSchedule(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	id, exists := s.entryIDs[name]
	if !exists {
		return fmt.Errorf("job with name '%s' not found", name)
	}

	s.cron.Remove(id)
	delete(s.entryIDs, name)
	log.Printf("Stopped schedule '%s'", name)

	return nil
}
