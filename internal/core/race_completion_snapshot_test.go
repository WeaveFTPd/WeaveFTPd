package core

import "testing"

type completionSnapshotBridge struct {
	MasterBridge
	present int
	crc     uint32
}

func (b *completionSnapshotBridge) GetSFVData(string) map[string]uint32 {
	return map[string]uint32{"a.rar": b.crc}
}
func (b *completionSnapshotBridge) GetVFSRaceStatsFresh(string) ([]VFSRaceUser, []VFSRaceGroup, int64, int, int) {
	return nil, nil, int64(b.present) * 100, b.present, 1
}
func (b *completionSnapshotBridge) GetRaceWallClockMilliseconds(string) int64 { return 1000 }

func TestUploadCompleteUsesFreshPresentCount(t *testing.T) {
	for _, crc := range []uint32{0, 123} {
		b := &completionSnapshotBridge{crc: crc}
		for _, present := range []int{0, 1, 0, 1} {
			b.present = present
			data := map[string]string{}
			_, _, _, _, _, complete := populateUploadRaceData(b, &Config{}, "/TV/release", "a.rar", 100, data)
			if complete != (present == 1) {
				t.Fatalf("CRC=%d present=%d complete=%v", crc, present, complete)
			}
			wantLeft := "1"
			if present == 1 {
				wantLeft = "0"
			}
			if data["t_filesleft"] != wantLeft {
				t.Fatalf("wrong missing count: %v", data)
			}
		}
	}
}
