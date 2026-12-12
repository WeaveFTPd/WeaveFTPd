package core

import (
	"sync"
	"testing"
)

type audioAnnouncementBridge struct {
	MasterBridge
	mu      sync.Mutex
	claimed map[string]bool
	fields  map[string]string
}

func (b *audioAnnouncementBridge) GetDirMediaInfo(string) map[string]string {
	return cloneStringMap(b.fields)
}
func (b *audioAnnouncementBridge) ClaimReleaseMetadataAnnouncement(dir, key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	k := dir + ":" + key
	if b.claimed[k] {
		return false
	}
	b.claimed[k] = true
	return true
}

type audioAnnouncementSink struct {
	mu     sync.Mutex
	events []Event
}

func (s *audioAnnouncementSink) Publish(e Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
	return nil
}
func (s *audioAnnouncementSink) Close() error { return nil }

func TestAudioAnnouncementCachedConcurrent(t *testing.T) {
	for _, section := range []string{"MP3", "FLAC"} {
		t.Run(section, func(t *testing.T) {
			enabled := true
			cfg := &Config{EventDispatcher: NewEventDispatcher(false)}
			cfg.Zipscript.Enabled = true
			cfg.Zipscript.Audio.Enabled = true
			cfg.Zipscript.Audio.STORMP3Info = &enabled
			cfg.Zipscript.Audio.STORFLACInfo = &enabled
			sink := &audioAnnouncementSink{}
			cfg.EventDispatcher.AddSink(sink)
			s := &Session{Config: cfg}
			bridge := &audioAnnouncementBridge{claimed: map[string]bool{}, fields: map[string]string{"genre": "Psychedelic", "year": "2026", "bitrate": "320", "sample_rate": "44100"}}
			dir := "/" + section + "/1127/Artist-Album-GRP"
			in := releaseUploadPipelineInput{UploadDir: dir, MediaInfoDir: dir, FilePath: dir + "/track", FileName: "track"}
			state := releaseUploadPipelineState{AudioFields: bridge.GetDirMediaInfo(dir)}
			// Cached metadata must not suppress the first successful upload event.
			emitReleaseUploadMetadata(s, bridge, in, state)
			if len(sink.events) != 1 || sink.events[0].Type != EventAudioInfo {
				t.Fatalf("cached upload emitted %v", sink.events)
			}
			var wg sync.WaitGroup
			for i := 0; i < 64; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					emitReleaseUploadMetadata(s, bridge, in, state)
					emitOrPrimeReleaseAudioInfo(s, bridge, dir)
				}()
			}
			wg.Wait()
			if len(sink.events) != 1 {
				t.Fatalf("duplicate events: %d", len(sink.events))
			}
			// A separate release has its own claim; race priming and upload delivery.
			other := dir + "-Other"
			for i := 0; i < 64; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					emitSTORSitebotAudioInfo(s, bridge, other, other+"/track", "track", 0, 0, bridge.fields)
					emitOrPrimeReleaseAudioInfo(s, bridge, other)
				}()
			}
			wg.Wait()
			if len(sink.events) != 2 {
				t.Fatalf("expected one event per release, got %d", len(sink.events))
			}
		})
	}
}

func TestAudioAnnouncementDoesNotClaimDisabledOrInvalid(t *testing.T) {
	enabled := false
	cfg := &Config{EventDispatcher: NewEventDispatcher(false)}
	cfg.Zipscript.Enabled = true
	cfg.Zipscript.Audio.Enabled = true
	cfg.Zipscript.Audio.STORMP3Info = &enabled
	sink := &audioAnnouncementSink{}
	cfg.EventDispatcher.AddSink(sink)
	s := &Session{Config: cfg}
	b := &audioAnnouncementBridge{claimed: map[string]bool{}, fields: map[string]string{"genre": "Psychedelic", "year": "2026"}}
	emit := func(fields map[string]string) {
		emitSTORSitebotAudioInfo(s, b, "/MP3/Release", "/MP3/Release/track.mp3", "track.mp3", 0, 0, fields)
	}
	emit(b.fields)
	enabled = true
	emit(nil)
	emit(map[string]string{"genre": "Psychedelic"})
	emitSTORSitebotAudioInfo(&Session{}, b, "/MP3/Release", "", "", 0, 0, b.fields)
	if len(b.claimed) != 0 || len(sink.events) != 0 {
		t.Fatal("invalid/disabled audio consumed claim")
	}
	emit(b.fields)
	emit(b.fields)
	if len(sink.events) != 1 {
		t.Fatalf("expected one valid event, got %d", len(sink.events))
	}
}
