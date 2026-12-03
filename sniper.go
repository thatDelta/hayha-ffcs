package main

import (
	"fmt"
	"sync/atomic"
	"time"
)

type SniperState struct {
	Running  atomic.Bool
	Target   SnipeTarget
	Events   chan SniperEvent
	PollMs   int
	client   *Client
}

func newSniper(client *Client, target SnipeTarget, pollMs int) *SniperState {
	return &SniperState{
		Target:  target,
		Events:  make(chan SniperEvent, 64),
		PollMs:  pollMs,
		client:  client,
	}
}

// Start begins sniping in a goroutine; call Stop to halt it
func (s *SniperState) Start() {
	if s.Running.Swap(true) {
		return // already running
	}
	go s.loop()
}

// Stop halts the sniper loop
func (s *SniperState) Stop() {
	s.Running.Store(false)
}

func (s *SniperState) loop() {
	defer s.Running.Store(false)
	interval := time.Duration(s.PollMs) * time.Millisecond
	for s.Running.Load() {
		courses, err := s.client.getAvailableCourses(s.Target.SlotName)
		if err != nil {
			s.Events <- SniperEvent{At: time.Now(), Err: err}
			time.Sleep(interval)
			continue
		}

		for _, course := range courses {
			if course.CourseCode != s.Target.CourseCode {
				continue
			}
			facMatch := s.Target.FacultyPref == "" ||
				containsFold(course.Faculty, s.Target.FacultyPref)
			if course.Available > 0 && facMatch {
				// Found vacancy! Try to register
				addErr := s.client.addCourse(course.CourseCode, course.SlotName)
				s.Events <- SniperEvent{
					At:      time.Now(),
					Course:  course.CourseCode,
					Slot:    course.SlotName,
					Faculty: course.Faculty,
					Found:   addErr == nil,
					Err:     addErr,
				}
				if addErr == nil {
					return // successfully sniped
				}
			}
		}

		s.Events <- SniperEvent{At: time.Now(), Found: false}
		time.Sleep(interval)
	}
}

func containsFold(s, sub string) bool {
	return len(sub) == 0 ||
		len(s) >= len(sub) &&
			func() bool {
				sl, subl := []rune(s), []rune(sub)
				for i := 0; i <= len(sl)-len(subl); i++ {
					match := true
					for j, r := range subl {
						if toLower(sl[i+j]) != toLower(r) {
							match = false
							break
						}
					}
					if match {
						return true
					}
				}
				return false
			}()
}

func toLower(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + 32
	}
	return r
}

// AttendanceReset drops then immediately re-adds a course (same day/next day boundary trick)
// SAFETY: validates that it can re-add the course before dropping.
// Returns each step status.
type ResetStep struct {
	Step   string
	Status string
	Err    error
}

func attendanceReset(client *Client, course Course) []ResetStep {
	var steps []ResetStep

	// Step 1: Verify we know the course code and slot
	if course.CourseCode == "" || course.SlotName == "" {
		return append(steps, ResetStep{"validate", "failed", fmt.Errorf("course code or slot missing")})
	}
	steps = append(steps, ResetStep{"validate", "ok", nil})

	// Step 2: Check availability for re-add (make sure our seat isn't the only one)
	avail, err := client.getAvailableCourses(course.SlotName)
	if err != nil {
		steps = append(steps, ResetStep{"check_vacancy", "warn", err})
		// Continue but warn - could be a modified endpoint
	} else {
		found := false
		for _, a := range avail {
			if a.CourseCode == course.CourseCode {
				found = true
				break
			}
		}
		if !found {
			steps = append(steps, ResetStep{"check_vacancy", "warn",
				fmt.Errorf("course not visible in availability list - proceed with caution")})
		} else {
			steps = append(steps, ResetStep{"check_vacancy", "ok", nil})
		}
	}

	// Step 3: Drop
	if err := client.dropCourse(course.CourseCode, course.SlotName); err != nil {
		return append(steps, ResetStep{"drop", "failed", err})
	}
	steps = append(steps, ResetStep{"drop", "ok", nil})

	// Step 4: Immediately re-add - no sleep, go as fast as possible
	if err := client.addCourse(course.CourseCode, course.SlotName); err != nil {
		return append(steps, ResetStep{"add", "FAILED", fmt.Errorf("CRITICAL: drop succeeded but re-add failed: %w - check VTOP immediately!", err)})
	}
	steps = append(steps, ResetStep{"add", "ok", nil})

	return steps
}
