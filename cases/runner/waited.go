package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	waitThatMakesAPlayLate = 250 * time.Millisecond
	mostPlays              = 10
)

type outcome struct {
	differences []string
	tooSoon     bool
	waited      time.Duration
}

func (o outcome) mayBeTheMachines() bool {
	return len(o.differences) > 0 && !o.tooSoon && o.waited >= waitThatMakesAPlayLate
}

func playUntilItCounts(playOnce func() (outcome, error)) (last outcome, late []outcome, err error) {
	for range mostPlays {
		if last, err = playOnce(); err != nil || !last.mayBeTheMachines() {
			return last, late, err
		}
		late = append(late, last)
	}
	return last, late[:len(late)-1], nil
}

type waits map[string]time.Duration

type look func(seen waits, group int) error

func (w waits) total() (total time.Duration) {
	for _, waited := range w {
		total += waited
	}
	return total
}

func (w waits) lookAtLinux(group int) error {
	if err := w.lookAt(filepath.Join("/proc", strconv.Itoa(os.Getpid()))); err != nil {
		return err
	}
	processes, err := filepath.Glob("/proc/[0-9]*")
	if err != nil {
		return err
	}
	for _, process := range processes {
		if groupOf(process) != group {
			continue
		}
		if err := w.lookAt(process); err != nil {
			return err
		}
	}
	return nil
}

func (w waits) lookAt(process string) error {
	threads, err := filepath.Glob(filepath.Join(process, "task/*/schedstat"))
	if err != nil {
		return err
	}
	for _, thread := range threads {
		text, err := os.ReadFile(thread)
		if err != nil {
			continue
		}
		var ran, waited time.Duration
		if _, err := fmt.Sscan(string(text), &ran, &waited); err != nil {
			return fmt.Errorf("%s: %w", thread, err)
		}
		w[thread] = max(w[thread], waited)
	}
	return nil
}

func groupOf(process string) int {
	stat, _ := os.ReadFile(filepath.Join(process, "stat"))
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(fields) < 3 {
		return 0
	}
	group, _ := strconv.Atoi(fields[2])
	return group
}
