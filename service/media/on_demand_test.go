package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type scanFunc func(context.Context, io.Reader) error

func (f scanFunc) Scan(ctx context.Context, data io.Reader) error {
	return f(ctx, data)
}

func TestOnDemandAttachmentStaysPrivateAndResumesAfterRestart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "private")
	scanning := make(chan struct{}, 1)
	s, err := NewOnDemand(root, scanFunc(func(ctx context.Context, r io.Reader) error {
		scanning <- struct{}{}
		<-ctx.Done()
		return ErrScanner
	}))
	if err != nil {
		t.Fatal(err)
	}
	data := testPNG()
	record := testRecord(data, "image")
	id, err := s.PutIncoming("one", "message", "sender", record)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := s.PutIncoming("one", "message", "sender", record)
	if err != nil || duplicate != id || s.scanQueue.Len() != 1 {
		t.Fatalf("duplicate attachment queued again: %s %v", duplicate, err)
	}
	legacy, err := s.Put("one", "historical", "sender", record)
	if err != nil {
		t.Fatal(err)
	}
	assertUnavailable := func(store *Store, account, id string, want error) {
		t.Helper()
		f, _, _, err := store.Open(context.Background(), account, id, nil)
		if f != nil || !errors.Is(err, want) {
			t.Fatalf("Open returned %v %v, want %v", f, err, want)
		}
	}
	assertUnavailable(s, "one", id, ErrPending)
	assertUnavailable(s, "two", id, ErrUnavailable)
	assertUnavailable(s, "one", legacy, ErrUnavailable)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.RunPending(ctx, func(_ context.Context, _ string, _ Record, f *LimitedFile) error {
			_, err := f.Write(data)
			return err
		})
	}()
	select {
	case <-scanning:
	case <-time.After(2 * time.Second):
		t.Fatal("the receipt did not start analysis")
	}
	assertUnavailable(s, "one", id, ErrPending)
	_, path, _ := s.paths("one", id)
	staged := strings.TrimSuffix(path, ".bin") + ".pending"
	if info, err := os.Stat(staged); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("the unverified bytes must be staged privately: %v %v", info, err)
	}
	cancel()
	<-done

	var scans, downloads atomic.Int32
	restarted, err := NewOnDemand(root, scanFunc(func(_ context.Context, r io.Reader) error {
		scans.Add(1)
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(data, got) {
			return ErrUnsafe
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	assertUnavailable(restarted, "one", id, ErrPending)
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go restarted.RunPending(ctx, func(context.Context, string, Record, *LimitedFile) error {
		downloads.Add(1)
		return ErrUnavailable
	})
	for successes := 0; successes < 2; {
		f, _, mime, err := restarted.Open(ctx, "one", id, nil)
		if errors.Is(err, ErrPending) && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(f)
		f.Close()
		if err != nil || mime != "image/png" || !bytes.Equal(data, got) {
			t.Fatalf("wrong released bytes or MIME: %s %v", mime, err)
		}
		successes++
	}
	if scans.Load() != 1 || downloads.Load() != 0 {
		t.Fatalf("wanted one scan and no second download, got %d scans, %d downloads", scans.Load(), downloads.Load())
	}
	corrupted := append([]byte(nil), data...)
	corrupted[len(corrupted)-1] ^= 1
	if err := os.WriteFile(path, corrupted, 0600); err != nil {
		t.Fatal(err)
	}
	assertUnavailable(restarted, "one", id, ErrUnsafe)
}

func TestOnDemandAttachmentRetriesAndRejects(t *testing.T) {
	data := testPNG()
	var scans int
	s, err := NewOnDemand(t.TempDir(), scanFunc(func(context.Context, io.Reader) error {
		scans++
		if scans == 1 {
			return ErrScanner
		}
		return ErrUnsafe
	}))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.PutIncoming("one", "message", "sender", testRecord(data, "image"))
	if err != nil {
		t.Fatal(err)
	}
	task, ok, _ := s.nextScan()
	if !ok {
		t.Fatal("missing initial scan")
	}
	var downloads int
	fetch := func(_ context.Context, _ string, _ Record, f *LimitedFile) error {
		downloads++
		_, err := f.Write(data)
		return err
	}
	ctx := context.Background()
	s.finishScan(task, s.scanReceived(ctx, task, fetch))
	f, _, _, err := s.Open(ctx, "one", id, nil)
	if f != nil || !errors.Is(err, ErrPending) {
		t.Fatalf("scanner failure must remain pending: %v %v", f, err)
	}
	retry := s.scanQueue.Front().Value.(scanTask)
	if retry.attempt != 1 || !retry.due.After(time.Now()) {
		t.Fatal("scanner retry was not delayed")
	}
	s.finishScan(retry, s.scanReceived(ctx, retry, fetch))
	f, _, _, err = s.Open(ctx, "one", id, nil)
	if f != nil || !errors.Is(err, ErrUnavailable) || downloads != 1 || scans != 2 {
		t.Fatalf("unsafe attachment must be rejected: %v %v (%d downloads, %d scans)", f, err, downloads, scans)
	}
}

func TestOnDemandScanTelemetryCorrelatesRequestAndResultWithoutAttachmentData(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })

	data := testPNG()
	record := testRecord(data, "image")
	record.Name = "private-attachment.png"
	ctx := context.Background()
	s, err := NewOnDemand(t.TempDir(), scanFunc(func(context.Context, io.Reader) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.PutIncoming("private-account", "private-message", "private-sender", record)
	if err != nil {
		t.Fatal(err)
	}
	if f, _, _, err := s.Open(ctx, "private-account", id, nil); f != nil || !errors.Is(err, ErrPending) {
		t.Fatalf("attachment should stay pending until scan: %v %v", f, err)
	}
	if logs.Len() != 0 {
		t.Fatalf("a pending read must not activate the scanner: %s", logs.String())
	}

	task, ok, _ := s.nextScan()
	if !ok {
		t.Fatal("missing inbound scan")
	}
	err = s.scanReceived(ctx, task, func(_ context.Context, _ string, _ Record, f *LimitedFile) error {
		_, err := f.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	s.finishScan(task, err)
	text := logs.String()
	start := regexp.MustCompile(`event=clamav_scan_start trigger=inbox_attachment operation_id=([A-Z2-7]+) attempt=1 pending_ms=[0-9]+`).FindStringSubmatch(text)
	if len(start) != 2 || !strings.Contains(text, "event=clamav_scan_result trigger=inbox_attachment operation_id="+start[1]+" result=clean elapsed_ms=") {
		t.Fatalf("missing matching start and result: %s", text)
	}
	for _, value := range []string{"private-attachment", "private-account", "private-message", "private-sender", id} {
		if strings.Contains(text, value) {
			t.Fatalf("private attachment information in telemetry: %s", text)
		}
	}
}

func TestOnDemandScannerCooldownAppliesToNewReceipts(t *testing.T) {
	s, err := NewOnDemand(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	record := testRecord(testPNG(), "image")
	if _, err = s.PutIncoming("one", "initial", "sender", record); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt <= len(scanRetryDelays); attempt++ {
		waiting := s.scanQueue.Front()
		task := waiting.Value.(scanTask)
		s.scanQueue.Remove(waiting)
		s.finishScan(task, ErrScanner)
	}
	if want := time.Now().Add(scannerRetryPause - time.Second); s.scannerRetryAt.Before(want) {
		t.Fatal("scanner retry pause did not start")
	}
	if _, err = s.PutIncoming("one", "new-during-cooldown", "sender", record); err != nil {
		t.Fatal(err)
	}
	if _, ok, wake := s.nextScan(); ok || wake == nil || s.scanQueue.Len() != 2 {
		t.Fatal("a new receipt bypassed the pause or a pending receipt was lost")
	}
	s.scannerRetryAt = time.Now().Add(-time.Second)
	task, ok, _ := s.nextScan()
	if !ok {
		t.Fatal("the worker did not resume after cooldown")
	}
	s.finishScan(task, nil)
	if s.scannerFailures != 0 || !s.scannerRetryAt.IsZero() {
		t.Fatal("recovered scanner did not reset its cooldown")
	}
}

func TestOnDemandModeKeepsAlreadyCleanCache(t *testing.T) {
	s := testStore(t)
	data := testPNG()
	id := storeID(t, s, data, "image")
	f, _, _, err := s.Open(context.Background(), "one", id, func(_ context.Context, _ Record, f *LimitedFile) error {
		_, err := f.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	// The same validated bytes are available even when the socket is absent.
	restarted, err := NewOnDemand(s.root, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, _, _, err = restarted.Open(context.Background(), "one", id, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}
