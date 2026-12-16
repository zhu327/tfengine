package db

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTruncateErrorMsgUTF8(t *testing.T) {
	// Build a string whose byte at maxTaskErrorLength falls inside a multi-byte rune.
	prefix := strings.Repeat("a", maxTaskErrorLength-1)
	msg := prefix + "中" + strings.Repeat("x", 100)
	got := truncateErrorMsg(msg)
	if !utf8.ValidString(got) {
		t.Fatalf("truncated message is not valid UTF-8: %q", got)
	}
	if len(got) > maxTaskErrorLength+16 {
		t.Fatalf("truncated message too long: %d bytes", len(got))
	}
	if !strings.HasSuffix(got, "... (truncated)") {
		t.Errorf("missing truncation suffix: %q", got[len(got)-20:])
	}

	invalid := "bad\xffutf8"
	if got := truncateErrorMsg(invalid); !utf8.ValidString(got) {
		t.Errorf("invalid UTF-8 was not sanitized: %q", got)
	}
}

func TestCanQueueTask(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name string
		task TfTask
		want bool
	}{
		{"pending", TfTask{Status: StatusPending}, true},
		{"failed", TfTask{Status: StatusFailed}, true},
		{"freshly queued", TfTask{Status: StatusQueued, UpdatedAt: now}, false},
		{"stale queued", TfTask{Status: StatusQueued, UpdatedAt: now.Add(-2 * queuedTaskStaleAfter)}, true},
		{"running", TfTask{Status: StatusRunning}, false},
		{"success", TfTask{Status: StatusSuccess}, false},
		{"cancelled", TfTask{Status: StatusCancelled}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := canQueueTask(tt.task, now); got != tt.want {
				t.Errorf("canQueueTask(%s) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestCleanLogChunk(t *testing.T) {
	if got := cleanLogChunk("bad\xffutf8"); !utf8.ValidString(got) {
		t.Errorf("invalid UTF-8 was not sanitized: %q", got)
	}

	head := "HEAD-MARKER"
	msg := head + strings.Repeat("x", maxLogChunkLength+1024)
	got := cleanLogChunk(msg)
	if !utf8.ValidString(got) {
		t.Fatalf("capped chunk is not valid UTF-8")
	}
	if strings.Contains(got, head) {
		t.Error("oversized chunk should keep the tail, not the head")
	}
	if !strings.Contains(got, "(log chunk truncated") {
		t.Errorf("expected truncation marker, got prefix %q", got[:40])
	}
	if len(got) > maxLogChunkLength+64 {
		t.Errorf("chunk too long after cap: %d", len(got))
	}
}

func TestBatchTaskFiles(t *testing.T) {
	mk := func(size int) *TfTaskFile { return &TfTaskFile{Content: make([]byte, size)} }

	files := []*TfTaskFile{mk(3 << 20), mk(2 << 20), mk(1 << 20), mk(8)}
	batches := batchTaskFiles(files, 4<<20, 100)
	if len(batches) != 2 {
		t.Fatalf("expected 2 batches by bytes, got %d", len(batches))
	}
	if len(batches[0]) != 1 || len(batches[1]) != 3 {
		t.Errorf("unexpected batch split by bytes: %d / %d", len(batches[0]), len(batches[1]))
	}

	small := []*TfTaskFile{mk(1), mk(1), mk(1)}
	batches = batchTaskFiles(small, 1<<20, 2)
	if len(batches) != 2 || len(batches[0]) != 2 || len(batches[1]) != 1 {
		t.Errorf("unexpected batch split by count: %+v", batches)
	}

	if got := batchTaskFiles(nil, 1<<20, 100); len(got) != 0 {
		t.Errorf("empty input should produce no batches, got %d", len(got))
	}
}

func TestTruncateErrorMsgShort(t *testing.T) {
	msg := "short error"
	if got := truncateErrorMsg(msg); got != msg {
		t.Errorf("truncateErrorMsg(%q) = %q", msg, got)
	}
}
