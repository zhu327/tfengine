package db

import (
	"strings"
	"testing"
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

func TestTruncateErrorMsgShort(t *testing.T) {
	msg := "short error"
	if got := truncateErrorMsg(msg); got != msg {
		t.Errorf("truncateErrorMsg(%q) = %q", msg, got)
	}
}
