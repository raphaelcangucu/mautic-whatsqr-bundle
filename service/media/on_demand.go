package media

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const OnDemandScanTimeout = 90 * time.Second
const queuedScanSuffix = ".scan.json"
const scannerRetryPause = 10 * time.Minute

var scanRetryDelays = [...]time.Duration{3 * time.Second, 15 * time.Second, 45 * time.Second}

type queuedRecord struct {
	Record
	Account string `json:"scan_account,omitempty"`
}

type scanTask struct {
	account, id, descriptor string
	attempt                 int
	due                     time.Time
}

func scanDescriptor(meta string) string {
	return strings.TrimSuffix(meta, ".json") + queuedScanSuffix
}

func (s *Store) restoreScan(path string) {
	f, err := openRegular(path)
	if err != nil {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxDescriptorBytes+1))
	var queued queuedRecord
	if err != nil || len(data) > maxDescriptorBytes || json.Unmarshal(data, &queued) != nil {
		return
	}
	id := strings.TrimSuffix(filepath.Base(path), queuedScanSuffix)
	meta, _, err := s.paths(queued.Account, id)
	if err == nil && scanDescriptor(meta) == path {
		s.enqueueScan(queued.Account, id, path)
	}
}

// Call while holding mu or while opening the store before starting the worker.
func (s *Store) enqueueScan(account, id, descriptor string) {
	if _, exists := s.scanTasks[descriptor]; exists {
		return
	}
	s.scanTasks[descriptor] = struct{}{}
	s.scanQueue.PushBack(scanTask{account: account, id: id, descriptor: descriptor})
	select {
	case s.scanReady <- struct{}{}:
	default:
	}
}

// RunPending processes real inbound attachments in one worker. The queued
// descriptor and staged bytes survive restarts and are never served directly.
func (s *Store) RunPending(ctx context.Context, fetch func(context.Context, string, Record, *LimitedFile) error) {
	if !s.onDemand {
		return
	}
	for ctx.Err() == nil {
		task, ok, wait := s.nextScan()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-s.scanReady:
			case <-wait:
			}
			continue
		}
		err := s.scanReceived(ctx, task, fetch)
		if ctx.Err() != nil {
			return
		}
		s.finishScan(task, err)
	}
}

func (s *Store) nextScan() (scanTask, bool, <-chan time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var earliest time.Time
	now := time.Now()
	if s.scannerRetryAt.After(now) {
		return scanTask{}, false, time.After(time.Until(s.scannerRetryAt))
	}
	for element := s.scanQueue.Front(); element != nil; element = element.Next() {
		task := element.Value.(scanTask)
		if !task.due.After(now) {
			s.scanQueue.Remove(element)
			return task, true, nil
		}
		if earliest.IsZero() || task.due.Before(earliest) {
			earliest = task.due
		}
	}
	if earliest.IsZero() {
		return scanTask{}, false, nil
	}
	return scanTask{}, false, time.After(time.Until(earliest))
}

func (s *Store) finishScan(task scanTask, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if errors.Is(err, ErrScanner) {
		s.scannerFailures++
		if s.scannerFailures >= len(scanRetryDelays)+1 {
			s.scannerRetryAt = time.Now().Add(scannerRetryPause)
			log.Printf("attachment scanner unavailable; pending analyses paused for %s", scannerRetryPause)
		}
		// Keep real receipts on disk and probe the scanner with queued bytes after
		// the pause. A new arrival during the pause cannot bypass it.
		delay := scanRetryDelays[min(task.attempt, len(scanRetryDelays)-1)]
		task.due = time.Now().Add(delay)
		task.attempt++
		s.scanQueue.PushBack(task)
		return
	}
	if err == nil || errors.Is(err, ErrTooLarge) || errors.Is(err, ErrUnsafe) {
		s.scannerFailures = 0
		s.scannerRetryAt = time.Time{}
		// A completed attachment has a verified .bin or no bytes at all.
		meta := strings.TrimSuffix(task.descriptor, queuedScanSuffix) + ".json"
		if renameErr := os.Rename(task.descriptor, meta); renameErr == nil {
			delete(s.scanTasks, task.descriptor)
			return
		}
	}
	if task.attempt < len(scanRetryDelays) {
		task.due = time.Now().Add(scanRetryDelays[task.attempt])
		task.attempt++
		s.scanQueue.PushBack(task)
		return
	}
	delete(s.scanTasks, task.descriptor)
	log.Printf("received attachment %s remains pending after %d analysis attempts", task.id, task.attempt+1)
}

func (s *Store) scanReceived(ctx context.Context, task scanTask, fetch func(context.Context, string, Record, *LimitedFile) error) error {
	record, err := s.Read(task.account, task.id)
	if err != nil {
		return err
	}
	_, path, err := s.paths(task.account, task.id)
	if err != nil {
		return err
	}
	if f, err := openRegular(path); err == nil {
		// A restart may have happened after release and before finalizing the queue.
		f.Close()
		return nil
	}

	staged := strings.TrimSuffix(path, ".bin") + ".pending"
	f, err := openRegular(staged)
	if err != nil {
		downloadCtx, cancel := context.WithTimeout(ctx, DownloadTimeout)
		err = s.save(downloadCtx, staged, record, func(ctx context.Context, record Record, f *LimitedFile) error {
			return fetch(ctx, task.account, record, f)
		}, func(f *os.File) error {
			return verify(f, record)
		})
		cancel()
		if err != nil {
			return err
		}
		f, err = openRegular(staged)
		if err != nil {
			return err
		}
	}
	defer f.Close()

	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	scanCtx, cancel := context.WithTimeout(ctx, OnDemandScanTimeout)
	started := time.Now()
	_, err = s.check(scanCtx, f, record)
	cancel()
	result := "clean"
	if errors.Is(err, ErrUnsafe) || errors.Is(err, ErrTooLarge) {
		result = "rejected"
	} else if err != nil {
		result = "pending"
	}
	log.Printf("received attachment %s analysis %s (%s)", task.id, result, time.Since(started).Round(time.Millisecond))
	if errors.Is(err, ErrUnsafe) || errors.Is(err, ErrTooLarge) {
		info, statErr := f.Stat()
		if statErr != nil {
			return statErr
		}
		if removeErr := os.Remove(staged); removeErr != nil {
			return removeErr
		}
		s.mu.Lock()
		s.bytes -= info.Size()
		s.mu.Unlock()
	}
	if err != nil {
		return err
	}
	return os.Rename(staged, path)
}
