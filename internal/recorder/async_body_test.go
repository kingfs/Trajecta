package recorder

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func openAsyncBodyTestFile(t *testing.T) (*os.File, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "body.bin")
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatalf("open staged body file: %v", err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file, path
}

func waitForAsyncBodyState(t *testing.T, w *AsyncBodyWriter, want asyncBodyState) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		w.mu.Lock()
		got := w.state
		w.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("async body writer state = %d, want %d", got, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAsyncBodyWriterWaitWritesChunksInOrder(t *testing.T) {
	file, path := openAsyncBodyTestFile(t)
	writer := NewAsyncBodyWriter(file, "write response body to cassette", nil)
	if got := writer.Stage(); got != "write response body to cassette" {
		t.Fatalf("Stage() = %q, want %q", got, "write response body to cassette")
	}

	chunks := [][]byte{[]byte("alpha"), []byte("-"), []byte("beta"), []byte("-"), []byte("gamma")}
	for _, chunk := range chunks {
		n, err := writer.Write(chunk)
		if err != nil {
			t.Fatalf("Write(%q) error = %v", chunk, err)
		}
		if n != len(chunk) {
			t.Fatalf("Write(%q) = %d bytes, want %d", chunk, n, len(chunk))
		}
	}
	if err := writer.Wait(); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	// Close and Wait are idempotent.
	if err := writer.Close(); err != nil {
		t.Fatalf("Close() after Wait error = %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "alpha-beta-gamma" {
		t.Fatalf("written body = %q (err=%v), want %q", got, err, "alpha-beta-gamma")
	}
	if _, err := writer.Write([]byte("late")); !errors.Is(err, ErrBodyWriterClosed) {
		t.Fatalf("Write after Wait error = %v, want ErrBodyWriterClosed", err)
	}
}

func TestAsyncBodyWriterRecordsFirstWriteError(t *testing.T) {
	file, path := openAsyncBodyTestFile(t)
	var calls atomic.Int32
	firstWritten := make(chan struct{})
	writer := NewAsyncBodyWriter(file, "write response body to cassette", func(f *os.File, data []byte) (int, error) {
		if calls.Add(1) == 1 {
			n, err := f.Write(data)
			close(firstWritten)
			return n, err
		}
		return 0, &os.PathError{Op: "write", Path: f.Name(), Err: syscall.ENOSPC}
	})

	if _, err := writer.Write([]byte("ok")); err != nil {
		t.Fatalf("first Write error = %v", err)
	}
	select {
	case <-firstWritten:
	case <-time.After(2 * time.Second):
		t.Fatal("first chunk was never written")
	}
	// The background writer may fail before or after this enqueue; both the
	// enqueue rejection and the later Wait report the same recorded first error.
	if _, err := writer.Write([]byte("fail")); err != nil && !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("second Write error = %v, want nil or ENOSPC", err)
	}
	if err := writer.Wait(); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("Wait() error = %v, want ENOSPC", err)
	}
	if err := writer.Err(); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("Err() = %v, want ENOSPC", err)
	}
	if _, err := writer.Write([]byte("after-failure")); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("Write after failure error = %v, want recorded ENOSPC", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "ok" {
		t.Fatalf("written body = %q (err=%v), want only the successful chunk", got, err)
	}
}

func TestAsyncBodyWriterAbortStopsWorkerAndDiscardsPending(t *testing.T) {
	file, path := openAsyncBodyTestFile(t)
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	var blockOnce sync.Once
	writer := newAsyncBodyWriter(file, "write response body to cassette", func(f *os.File, data []byte) (int, error) {
		calls.Add(1)
		blockOnce.Do(func() {
			close(firstStarted)
			<-release
		})
		return f.Write(data)
	}, 1, 1<<20)

	if _, err := writer.Write([]byte("first")); err != nil {
		t.Fatalf("Write(first) error = %v", err)
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background writer never started")
	}
	if _, err := writer.Write([]byte("second")); err != nil {
		t.Fatalf("Write(second) error = %v", err)
	}
	// The queue bound is one chunk, so a second queued chunk makes this Write
	// wait for capacity; Abort must unblock it without writing the pending data.
	blocked := make(chan error, 1)
	go func() {
		_, err := writer.Write([]byte("third"))
		blocked <- err
	}()
	abortDone := make(chan struct{})
	go func() {
		writer.Abort()
		close(abortDone)
	}()
	waitForAsyncBodyState(t, writer, asyncBodyAborted)
	close(release)
	select {
	case <-abortDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Abort() did not return after the in-flight write finished")
	}
	select {
	case err := <-blocked:
		if !errors.Is(err, ErrBodyWriterAborted) {
			t.Fatalf("backpressured Write error = %v, want ErrBodyWriterAborted", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("backpressured Write was not released by Abort")
	}
	// Repeated Abort and a later Wait stay idempotent.
	writer.Abort()
	writer.Abort()
	if err := writer.Wait(); !errors.Is(err, ErrBodyWriterAborted) {
		t.Fatalf("Wait() after Abort error = %v, want ErrBodyWriterAborted", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "first" {
		t.Fatalf("written body = %q (err=%v), want only the in-flight chunk", got, err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("low-level write calls = %d, want 1 (pending chunks discarded)", got)
	}
}

func TestAsyncBodyWriterAppliesChunkBackpressureInsteadOfDropping(t *testing.T) {
	file, path := openAsyncBodyTestFile(t)
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	var blockOnce sync.Once
	writer := newAsyncBodyWriter(file, "write response body to cassette", func(f *os.File, data []byte) (int, error) {
		calls.Add(1)
		blockOnce.Do(func() {
			close(firstStarted)
			<-release
		})
		return f.Write(data)
	}, 2, 1<<20)

	if _, err := writer.Write([]byte("a")); err != nil {
		t.Fatalf("Write(a) error = %v", err)
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background writer never started")
	}
	if _, err := writer.Write([]byte("b")); err != nil {
		t.Fatalf("Write(b) error = %v", err)
	}
	if _, err := writer.Write([]byte("c")); err != nil {
		t.Fatalf("Write(c) error = %v", err)
	}
	blocked := make(chan error, 1)
	go func() {
		_, err := writer.Write([]byte("d"))
		blocked <- err
	}()
	select {
	case err := <-blocked:
		t.Fatalf("Write(d) returned before queue capacity was freed: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-blocked:
		if err != nil {
			t.Fatalf("backpressured Write(d) error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("backpressured Write(d) did not resume")
	}
	if err := writer.Wait(); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "abcd" {
		t.Fatalf("written body = %q (err=%v), want %q", got, err, "abcd")
	}
}

func TestAsyncBodyWriterByteBudgetAppliesBackpressure(t *testing.T) {
	file, path := openAsyncBodyTestFile(t)
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var blockOnce sync.Once
	writer := newAsyncBodyWriter(file, "write response body to cassette", func(f *os.File, data []byte) (int, error) {
		blockOnce.Do(func() {
			close(firstStarted)
			<-release
		})
		return f.Write(data)
	}, 10, 4)

	if _, err := writer.Write([]byte("123")); err != nil {
		t.Fatalf("Write(123) error = %v", err)
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background writer never started")
	}
	if _, err := writer.Write([]byte("456")); err != nil {
		t.Fatalf("Write(456) error = %v", err)
	}
	blocked := make(chan error, 1)
	go func() {
		_, err := writer.Write([]byte("789"))
		blocked <- err
	}()
	select {
	case err := <-blocked:
		t.Fatalf("Write(789) returned before the byte budget was freed: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-blocked:
		if err != nil {
			t.Fatalf("backpressured Write(789) error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("backpressured Write(789) did not resume")
	}
	if err := writer.Wait(); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "123456789" {
		t.Fatalf("written body = %q (err=%v), want %q", got, err, "123456789")
	}
}

func TestAsyncBodyWriterTreatsShortWriteAsError(t *testing.T) {
	file, _ := openAsyncBodyTestFile(t)
	writer := NewAsyncBodyWriter(file, "write response body to cassette", func(f *os.File, data []byte) (int, error) {
		return len(data) - 1, nil
	})
	if _, err := writer.Write([]byte("abc")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if err := writer.Wait(); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("Wait() error = %v, want io.ErrShortWrite", err)
	}
}
