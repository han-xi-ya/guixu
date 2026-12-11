package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

const logPrefix = "guixu-window-"

// Only closed-vocabulary events go to disk; never pass a diagnostic or user input.
type windowEvent uint8

const (
	windowOpened windowEvent = iota
	windowHidden
	windowRestored
	windowClosed
)

func writeWindowEvent(root *os.Root, now time.Time, event windowEvent) error {
	name := logPrefix + now.Format(time.DateOnly) + ".log"
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("日志目标不是常规文件")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := root.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, now.Format(time.RFC3339), [...]string{"opened", "hidden", "restored", "closed"}[event])
	return errors.Join(err, f.Close())
}

func pruneWindowLogs(root *os.Root, now time.Time, days int) error {
	files, err := root.Open(".")
	if err != nil {
		return err
	}
	defer files.Close()
	entries, err := files.ReadDir(-1)
	if err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, 1-days).Format(time.DateOnly)
	var failures error
	for _, e := range entries {
		name := e.Name()
		date, ok := strings.CutPrefix(name, logPrefix)
		if !ok || !e.Type().IsRegular() {
			continue
		}
		date, ok = strings.CutSuffix(date, ".log")
		if !ok || date >= cutoff {
			continue
		}
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			continue
		}
		failures = errors.Join(failures, root.Remove(name))
	}
	return failures
}
