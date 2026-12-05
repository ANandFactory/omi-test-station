package station

import (
	"bytes"
	"os"
	"sync"
	"time"
)

type LogCapture struct {
	buf     bytes.Buffer
	mu      sync.Mutex
	origOut *os.File
	origErr *os.File
	pipeOut *os.File
	pipeErr *os.File
	readOut *os.File
	readErr *os.File
	done    chan struct{}
}

var activeLogCapture *LogCapture

func StartLogCapture() {
	lc := &LogCapture{
		origOut: os.Stdout,
		origErr: os.Stderr,
		done:    make(chan struct{}),
	}

	outR, outW, err := os.Pipe()
	if err != nil {
		return
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return
	}

	lc.pipeOut = outW
	lc.pipeErr = errW
	lc.readOut = outR
	lc.readErr = errR

	os.Stdout = outW
	os.Stderr = errW

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		lc.tee(outR, lc.origOut)
	}()
	go func() {
		defer wg.Done()
		lc.tee(errR, lc.origErr)
	}()
	go func() {
		wg.Wait()
		close(lc.done)
	}()

	activeLogCapture = lc
}

func (lc *LogCapture) tee(r, orig *os.File) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			orig.Write(buf[:n])
			lc.mu.Lock()
			lc.buf.Write(buf[:n])
			lc.mu.Unlock()
		}
		if err != nil {
			break
		}
	}
}

func StopLogCapture() []byte {
	lc := activeLogCapture
	if lc == nil {
		return nil
	}
	activeLogCapture = nil

	os.Stdout = lc.origOut
	os.Stderr = lc.origErr
	lc.pipeOut.Close()
	lc.pipeErr.Close()
	// Subprocesses (BLE bridge, etc.) may hold inherited pipe fds —
	// close read ends after a grace period to unblock tee goroutines.
	select {
	case <-lc.done:
	case <-time.After(2 * time.Second):
		lc.readOut.Close()
		lc.readErr.Close()
		select {
		case <-lc.done:
		case <-time.After(3 * time.Second):
		}
	}

	lc.mu.Lock()
	defer lc.mu.Unlock()
	data := make([]byte, lc.buf.Len())
	copy(data, lc.buf.Bytes())
	return data
}

func GetCapturedLog() []byte {
	lc := activeLogCapture
	if lc == nil {
		return nil
	}
	lc.mu.Lock()
	defer lc.mu.Unlock()
	data := make([]byte, lc.buf.Len())
	copy(data, lc.buf.Bytes())
	return data
}
