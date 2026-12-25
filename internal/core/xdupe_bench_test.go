package core

import (
	"errors"
	"fmt"
	"testing"
)

type xdupeBenchBridge struct {
	MasterBridge
	files []MasterFileEntry
	lists int
}

func (b *xdupeBenchBridge) ListDir(string) []MasterFileEntry {
	b.lists++
	return b.files
}

func BenchmarkXDupeReply(b *testing.B) {
	for _, mode := range []int{0, 3} {
		b.Run(fmt.Sprintf("mode%d", mode), func(b *testing.B) {
			bridge := &xdupeBenchBridge{}
			for i := 0; i < 500; i++ {
				bridge.files = append(bridge.files, MasterFileEntry{Name: fmt.Sprintf("Part%03d.rar", i*73%500), Size: 1024})
			}
			conn := &bufferConn{}
			s := &Session{Conn: conn, Config: &Config{XdupeEnabled: true}, XDupeMode: mode}
			err := errors.New("file exists")
			b.ReportAllocs()
			for b.Loop() {
				conn.Reset()
				if !writeDuplicateUploadResponse(s, bridge, "/dir", "Part001.rar", err) {
					b.Fatal("not handled")
				}
			}
			b.ReportMetric(float64(bridge.lists)/float64(b.N), "lists/op")
		})
	}
}
