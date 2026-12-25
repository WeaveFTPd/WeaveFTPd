package core

import (
	"bytes"
	"strings"
	"testing"
)

func TestTemporaryUploadBusyResponseIsRetryable(t *testing.T) {
	var buf bytes.Buffer

	writeTemporaryUploadBusyResponse(&buf, "file.r00")

	got := buf.String()
	if !strings.HasPrefix(got, "450 ") {
		t.Fatalf("busy upload response must be temporary 450, got %q", got)
	}
	if strings.Contains(got, "553") || strings.Contains(strings.ToUpper(got), "X-DUPE") {
		t.Fatalf("busy upload response must not look like a permanent dupe: %q", got)
	}
}

func TestUploadAlreadyInProgressResponseLooksLikeDuplicate(t *testing.T) {
	conn := &bufferConn{}
	s := &Session{
		Conn: conn,
		Config: &Config{
			XdupeEnabled: true,
		},
		XDupeMode: 3,
	}

	writeUploadAlreadyInProgressResponse(s, "file.r00", []string{"file.r01"})

	got := conn.String()
	if !strings.Contains(got, "553-X-DUPE: file.r00") {
		t.Fatalf("expected in-progress file in X-DUPE response, got %q", got)
	}
	if !strings.Contains(got, "553 File is being uploaded by another session\r\n") {
		t.Fatalf("expected in-progress duplicate response, got %q", got)
	}
	if strings.Contains(got, "(X-DUPE)") {
		t.Fatalf("final duplicate response should not include an X-DUPE suffix, got %q", got)
	}
	if strings.Contains(got, "450 ") || strings.Contains(strings.ToLower(got), "retry later") {
		t.Fatalf("in-progress upload should not ask racing clients to retry the same file, got %q", got)
	}
}

func TestUploadAlreadyInProgressResponseLooksLikeDuplicateWithoutXDupe(t *testing.T) {
	conn := &bufferConn{}
	s := &Session{
		Conn: conn,
		Config: &Config{
			XdupeEnabled: true,
		},
	}

	writeUploadAlreadyInProgressResponse(s, "file.r00", []string{"file.r01"})

	got := conn.String()
	if got != "553 File is being uploaded by another session\r\n" {
		t.Fatalf("expected plain in-progress duplicate response when SITE XDUPE is off, got %q", got)
	}
	if !strings.Contains(got, "uploaded by") {
		t.Fatalf("cbftp duplicate detection expects 'uploaded by' in non-XDUPE replies, got %q", got)
	}
	if strings.Contains(strings.ToUpper(got), "X-DUPE") {
		t.Fatalf("did not expect X-DUPE text when session mode is disabled, got %q", got)
	}
}

func TestDuplicateResponseDoesNotEmitXDupeWhenSessionModeDisabled(t *testing.T) {
	conn := &bufferConn{}
	s := &Session{
		Conn: conn,
		Config: &Config{
			XdupeEnabled: true,
		},
	}

	writeDuplicateFileResponse(s, "file.r00", []string{"file.r01"})

	got := conn.String()
	if got != "553 File exists.\r\n" {
		t.Fatalf("expected plain duplicate response when SITE XDUPE is off, got %q", got)
	}
	if strings.Contains(strings.ToUpper(got), "X-DUPE") {
		t.Fatalf("did not expect X-DUPE text when session mode is disabled, got %q", got)
	}
}

func TestDuplicateResponseWithXDupe(t *testing.T) {
	conn := &bufferConn{}
	s := &Session{
		Conn: conn,
		Config: &Config{
			XdupeEnabled: true,
		},
		XDupeMode: 3,
	}

	writeDuplicateFileResponse(s, "file.r00", []string{"file.r01"})

	got := conn.String()
	if !strings.Contains(got, "553-X-DUPE: file.r00") {
		t.Fatalf("expected duplicate filename in X-DUPE response, got %q", got)
	}
	if !strings.HasSuffix(got, "553 File exists.\r\n") {
		t.Fatalf("expected final duplicate response, got %q", got)
	}
}

func TestValidationDeleteResponsesAreTransferFailures(t *testing.T) {
	var zip bytes.Buffer
	writeZipIntegrityFailureDeleteResponse(&zip)
	if !strings.HasPrefix(zip.String(), "426 ") {
		t.Fatalf("zip delete response must fail the transfer, got %q", zip.String())
	}

	var crc bytes.Buffer
	writeChecksumMismatchDeleteResponse(&crc, 0x12345678, 0x90ABCDEF)
	got := crc.String()
	if !strings.Contains(got, "426- checksum mismatch") || !strings.Contains(got, "\r\n426 Checksum mismatch") {
		t.Fatalf("CRC delete response must be a 426 multiline failure, got %q", got)
	}
	if strings.Contains(got, "226") {
		t.Fatalf("CRC delete response must not contain success code 226, got %q", got)
	}
}

type pendingReplyTestBridge struct {
	pending bool
}

func (b pendingReplyTestBridge) PendingUploadExists(string) bool {
	return b.pending
}

func TestPendingUploadForReplyUsesOptionalBridgeSignal(t *testing.T) {
	if !pendingUploadForReply(pendingReplyTestBridge{pending: true}, "/race/file.r00") {
		t.Fatalf("expected pending upload to be detected")
	}
	if pendingUploadForReply(pendingReplyTestBridge{}, "/race/file.r00") {
		t.Fatalf("did not expect pending upload for false bridge signal")
	}
	if pendingUploadForReply(struct{}{}, "/race/file.r00") {
		t.Fatalf("bridge without pending signal should not report pending")
	}
}
