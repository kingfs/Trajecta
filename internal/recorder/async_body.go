package recorder

import (
	"errors"
	"io"
	"os"
	"sync"
)

const (
	// DefaultBodyWriterMaxChunks bounds how many response-body chunks may be
	// queued for the background writer before Write applies backpressure.
	DefaultBodyWriterMaxChunks = 64
	// DefaultBodyWriterMaxBytes bounds the queued response-body bytes as well.
	// A single chunk larger than this is still accepted when nothing else is
	// queued, so a large copy buffer never deadlocks the producer.
	DefaultBodyWriterMaxBytes = 1 << 20
)

var (
	// ErrBodyWriterClosed is returned by Write once Wait/Close has begun (or
	// finished) draining the writer.
	ErrBodyWriterClosed = errors.New("recorder: async body writer is closed")
	// ErrBodyWriterAborted is returned when the writer was stopped before its
	// queued data was written, or by Wait when it was already aborted.
	ErrBodyWriterAborted = errors.New("recorder: async body writer was aborted")
)

// BodyWriteFunc is the low-level cassette write used by an async body writer.
// The proxy passes responseCassetteWrite here so its failure-injection seam
// keeps covering the asynchronous body path too.
type BodyWriteFunc func(file *os.File, data []byte) (int, error)

type asyncBodyState uint8

const (
	asyncBodyActive asyncBodyState = iota
	asyncBodyDraining
	asyncBodyAborted
	asyncBodyFailed
	asyncBodyFinished
)

// AsyncBodyWriter moves the response-body writes of one cassette off the
// request goroutine while keeping them ordered, bounded and lossless.
//
// Write copies the caller's buffer, enqueues it and returns immediately. A
// single background goroutine writes the queued chunks in order to the cassette
// file and records the first write error. The queue is bounded: when it is
// full, Write blocks (backpressure) instead of dropping bytes or growing
// without bound.
//
// Lifecycle:
//   - Wait (or Close) closes the queue, drains every queued chunk, waits for the
//     goroutine to exit and returns the first write error. Repeated calls return
//     the same result.
//   - Abort stops the goroutine, discards unwritten chunks and waits for it to
//     exit. It is idempotent; after Abort the caller may close the cassette file
//     without racing a background write.
//
// The zero value is not usable; construct with NewAsyncBodyWriter or
// Recorder.BeginBodyWriter.
type AsyncBodyWriter struct {
	file    *os.File
	writeFn BodyWriteFunc
	stage   string

	maxChunks int
	maxBytes  int

	mu       sync.Mutex
	cond     *sync.Cond
	queue    [][]byte
	bytes    int
	state    asyncBodyState
	firstErr error

	done chan struct{}
}

// NewAsyncBodyWriter starts a bounded writer for file. stage names the owning
// path for failure classification (for example "write response body to
// cassette"). A nil writeFn writes directly to file.
func NewAsyncBodyWriter(file *os.File, stage string, writeFn BodyWriteFunc) *AsyncBodyWriter {
	return newAsyncBodyWriter(file, stage, writeFn, DefaultBodyWriterMaxChunks, DefaultBodyWriterMaxBytes)
}

func newAsyncBodyWriter(file *os.File, stage string, writeFn BodyWriteFunc, maxChunks, maxBytes int) *AsyncBodyWriter {
	if writeFn == nil {
		writeFn = func(f *os.File, data []byte) (int, error) { return f.Write(data) }
	}
	if maxChunks <= 0 {
		maxChunks = DefaultBodyWriterMaxChunks
	}
	if maxBytes <= 0 {
		maxBytes = DefaultBodyWriterMaxBytes
	}
	w := &AsyncBodyWriter{
		file:      file,
		writeFn:   writeFn,
		stage:     stage,
		maxChunks: maxChunks,
		maxBytes:  maxBytes,
		state:     asyncBodyActive,
		done:      make(chan struct{}),
	}
	w.cond = sync.NewCond(&w.mu)
	go w.run()
	return w
}

// Stage returns the failure-classification stage recorded at construction.
func (w *AsyncBodyWriter) Stage() string {
	if w == nil {
		return ""
	}
	return w.stage
}

// Err returns the first background write failure observed so far, if any.
func (w *AsyncBodyWriter) Err() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.firstErr
}

// Write copies data into the bounded queue and returns once it is accepted.
// When the queue is full it blocks until the background writer frees space (or
// the writer fails, is drained or is aborted); it never silently drops bytes.
func (w *AsyncBodyWriter) Write(data []byte) (int, error) {
	if w == nil {
		return 0, errors.New("recorder: nil async body writer")
	}
	if len(data) == 0 {
		return 0, nil
	}
	// The caller (for example UsageSniffer reading into a reused buffer) may
	// overwrite data as soon as Write returns; copy it before enqueueing.
	chunk := make([]byte, len(data))
	copy(chunk, data)

	w.mu.Lock()
	defer w.mu.Unlock()
	for {
		switch w.state {
		case asyncBodyFailed:
			if w.firstErr != nil {
				return 0, w.firstErr
			}
			return 0, errors.New("recorder: async body writer failed")
		case asyncBodyAborted:
			return 0, ErrBodyWriterAborted
		case asyncBodyDraining, asyncBodyFinished:
			return 0, ErrBodyWriterClosed
		}
		if w.hasRoomLocked(len(chunk)) {
			w.queue = append(w.queue, chunk)
			w.bytes += len(chunk)
			w.cond.Broadcast()
			return len(data), nil
		}
		// Queue full: apply backpressure until the worker drains a chunk or the
		// writer leaves the active state.
		w.cond.Wait()
	}
}

func (w *AsyncBodyWriter) hasRoomLocked(size int) bool {
	if len(w.queue) == 0 {
		// Always accept at least one chunk so a buffer larger than maxBytes
		// cannot deadlock against an empty queue.
		return true
	}
	if len(w.queue) >= w.maxChunks {
		return false
	}
	if w.maxBytes > 0 && w.bytes+size > w.maxBytes {
		return false
	}
	return true
}

// Wait closes the queue, waits for every accepted chunk to be written and
// returns the first write error (or ErrBodyWriterAborted if Abort won).
func (w *AsyncBodyWriter) Wait() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	if w.state == asyncBodyActive {
		w.state = asyncBodyDraining
		w.cond.Broadcast()
	}
	w.mu.Unlock()

	<-w.done

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.firstErr != nil {
		return w.firstErr
	}
	if w.state == asyncBodyAborted {
		return ErrBodyWriterAborted
	}
	return nil
}

// Close is Wait: it drains the writer and returns the first write error.
func (w *AsyncBodyWriter) Close() error {
	return w.Wait()
}

// Abort stops the background writer and discards any chunks that were not
// written yet, then waits for the goroutine to exit so the cassette file can be
// closed or removed safely. It is idempotent.
func (w *AsyncBodyWriter) Abort() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.state == asyncBodyActive || w.state == asyncBodyDraining {
		w.state = asyncBodyAborted
		w.queue = nil
		w.bytes = 0
		w.cond.Broadcast()
	}
	w.mu.Unlock()
	<-w.done
}

func (w *AsyncBodyWriter) run() {
	defer close(w.done)
	for {
		w.mu.Lock()
		for len(w.queue) == 0 && w.state == asyncBodyActive {
			w.cond.Wait()
		}
		if w.state == asyncBodyAborted {
			w.queue = nil
			w.bytes = 0
			w.cond.Broadcast()
			w.mu.Unlock()
			return
		}
		if len(w.queue) == 0 {
			if w.state == asyncBodyDraining {
				w.state = asyncBodyFinished
			}
			w.cond.Broadcast()
			w.mu.Unlock()
			return
		}
		chunk := w.queue[0]
		w.queue[0] = nil
		w.queue = w.queue[1:]
		w.bytes -= len(chunk)
		// Wake any producer waiting for queue space before doing the disk write.
		w.cond.Broadcast()
		w.mu.Unlock()

		n, err := w.writeFn(w.file, chunk)
		if err == nil && n != len(chunk) {
			err = io.ErrShortWrite
		}
		if err != nil {
			w.mu.Lock()
			if w.firstErr == nil {
				w.firstErr = err
			}
			if w.state != asyncBodyAborted {
				w.state = asyncBodyFailed
			}
			w.queue = nil
			w.bytes = 0
			w.cond.Broadcast()
			w.mu.Unlock()
			return
		}
	}
}

// BeginBodyWriter attaches a bounded asynchronous body writer to info, or
// returns the existing one when a body writer was already started for the same
// recording. writeFn is the low-level write seam (the proxy passes
// responseCassetteWrite so its test hook still injects failures into the
// asynchronous path). A nil recorder is tolerated; the writer is still attached
// to info and the caller remains responsible for Wait/Abort.
func (r *Recorder) BeginBodyWriter(info *LogInfo, stage string, writeFn BodyWriteFunc) *AsyncBodyWriter {
	if info == nil || info.File == nil {
		return nil
	}
	if info.PendingBody != nil {
		return info.PendingBody
	}
	w := NewAsyncBodyWriter(info.File, stage, writeFn)
	info.PendingBody = w
	if r != nil {
		r.bodyMu.Lock()
		if r.bodyWriters == nil {
			r.bodyWriters = make(map[*AsyncBodyWriter]struct{})
		}
		r.bodyWriters[w] = struct{}{}
		r.bodyMu.Unlock()
	}
	return w
}

// WaitBodyWriter drains the pending async body writer on info (if any), detaches
// it and returns its first write error. It is a no-op when no body writer was
// started.
func (r *Recorder) WaitBodyWriter(info *LogInfo) error {
	if info == nil {
		return nil
	}
	w := info.PendingBody
	if w == nil {
		return nil
	}
	err := w.Wait()
	info.PendingBody = nil
	if r != nil {
		r.bodyMu.Lock()
		delete(r.bodyWriters, w)
		r.bodyMu.Unlock()
	}
	return err
}

// AbortBodyWriter stops and discards the pending async body writer on info (if
// any) and waits for its goroutine to exit. Callers must invoke this before
// closing or removing the cassette file.
func (r *Recorder) AbortBodyWriter(info *LogInfo) {
	if info == nil {
		return
	}
	w := info.PendingBody
	if w == nil {
		return
	}
	w.Abort()
	info.PendingBody = nil
	if r != nil {
		r.bodyMu.Lock()
		delete(r.bodyWriters, w)
		r.bodyMu.Unlock()
	}
}

// abortTrackedBodyWriters stops any writers that were created but never waited
// on or aborted. Shutdown calls it after the finalize queue drained so a
// forgotten recording cannot leak a goroutine or write after its file closes.
func (r *Recorder) abortTrackedBodyWriters() {
	if r == nil {
		return
	}
	r.bodyMu.Lock()
	writers := make([]*AsyncBodyWriter, 0, len(r.bodyWriters))
	for w := range r.bodyWriters {
		writers = append(writers, w)
	}
	r.bodyWriters = nil
	r.bodyMu.Unlock()
	for _, w := range writers {
		w.Abort()
	}
}

// bodyWriteAbortError marks an error already reported through
// AbortIncompleteRecording so the finalize failure hook does not add a second
// recording_finalize_failed event on top of the owning capacity or
// recording_write_failed event.
type bodyWriteAbortError struct {
	err error
}

func (e *bodyWriteAbortError) Error() string {
	if e == nil || e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *bodyWriteAbortError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}
