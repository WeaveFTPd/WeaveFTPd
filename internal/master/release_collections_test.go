package master

import (
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"weaveftpd/internal/core"
	"weaveftpd/internal/zipscript"
)

func collectionTestBridge() *Bridge {
	b := &Bridge{sm: NewSlaveManager("127.0.0.1", 1099, false, "", "", 60)}
	b.SetReleaseCollections(core.ReleaseCollectionsConfig{Incomplete: core.ReleaseCollectionConfig{Enabled: true, Name: "Incomplete Releases"}, Nuked: core.ReleaseCollectionConfig{Enabled: true, Name: "Nuked Releases"}})
	return b
}

func TestReleaseCollectionsReadableNames(t *testing.T) {
	for input, want := range map[string]string{
		"/FOREIGN/TV-FR/[NUKED]-Release": "[FOREIGN > TV-FR] Release",
		"/ARCHIVE/MP3/1124/Release":      "[ARCHIVE > MP3 > 1124] Release",
		"/TV/Release":                    "[TV] Release",
	} {
		if got := releaseCollectionName(input); got != want {
			t.Errorf("%s: got %q, want %q", input, got, want)
		}
	}
	if releaseCollectionName("/A > B/Release") == releaseCollectionName("/A/B/Release") {
		t.Fatal("literal separator collides with nested path")
	}
	b := collectionTestBridge()
	b.sm.GetVFS().AddFile("/TV/[NUKED]-Release", VFSFile{IsDir: true})
	if got := b.ResolvePath("/Nuked Releases/[TV] Release"); got != "/TV/[NUKED]-Release" {
		t.Fatalf("readable alias changed target: %s", got)
	}
}

func TestReleaseCollectionsRootSymlinks(t *testing.T) {
	b := collectionTestBridge()
	b.SetReleaseCollections(core.ReleaseCollectionsConfig{Incomplete: core.ReleaseCollectionConfig{Enabled: true}, Nuked: core.ReleaseCollectionConfig{Enabled: true}})
	addCollectionRelease(b.sm.GetVFS(), "/TV/Release")
	b.sm.GetVFS().AddFile("/TV/[NUKED]-Other", VFSFile{IsDir: true})
	for _, name := range []string{"[Incomplete Releases]", "[Nuked Releases]"} {
		alias := "/" + name
		e, ok := b.GetPathEntry(alias)
		if !ok || !e.IsSymlink || !e.IsDir || e.LinkTarget == alias || e.LinkTarget == "" {
			t.Fatalf("invalid root link: %+v", e)
		}
		if b.ResolvePath(alias) != alias || b.ResolvePath(e.LinkTarget) != alias || b.ResolvePath(alias+"/") != alias {
			t.Fatal("root link resolution must retain the public name")
		}
		target, ok := b.GetPathEntry(e.LinkTarget)
		if !ok || !target.IsDir || target.IsSymlink || !b.FileExists(e.LinkTarget) {
			t.Fatal("backing directory missing")
		}
		entries := b.ListDir(e.LinkTarget)
		if len(entries) != 1 || len(b.ListDir(alias)) != 1 {
			t.Fatal("link and target listings differ")
		}
		if b.ResolvePath(path.Join(e.LinkTarget, entries[0].Name)) != entries[0].LinkTarget {
			t.Fatal("nested release link broken")
		}
		if b.ResolvePath(path.Join(alias, entries[0].Name)) != entries[0].LinkTarget {
			t.Fatal("public nested release link broken")
		}
		if err := b.MakeDir(e.LinkTarget+"/test", "u", "g"); err == nil {
			t.Fatal("backing directory is writable")
		}
		for _, rootEntry := range b.ListDir("/") {
			if rootEntry.Name == path.Base(e.LinkTarget) {
				t.Fatal("backing directory advertised in root")
			}
		}
	}
	b.SetReleaseCollections(core.ReleaseCollectionsConfig{})
	if b.FileExists(collectionTarget(false)) || b.FileExists("/[Incomplete Releases]") {
		t.Fatal("disabled collection remains accessible")
	}
}

func addCollectionRelease(v *VirtualFileSystem, p string) {
	v.AddFile(p, VFSFile{IsDir: true})
	v.AddFile(p+"/test.sfv", VFSFile{Size: 10, Checksum: 42})
	v.SetSFVDataWithChecksum(p, "test.sfv", 42, map[string]uint32{"test.rar": 123})
}

func TestReleaseCollectionsLifecycle(t *testing.T) {
	b := collectionTestBridge()
	v := b.sm.GetVFS()
	addCollectionRelease(v, "/TV/release")
	entries := b.ListDir("/Incomplete Releases")
	if len(entries) != 1 || entries[0].LinkTarget != "/TV/release" || !entries[0].CollectionLink {
		t.Fatalf("entries: %+v", entries)
	}
	alias := path.Join("/Incomplete Releases", entries[0].Name)
	if got := b.ResolvePath(alias + "/test.sfv"); got != "/TV/release/test.sfv" {
		t.Fatal(got)
	}
	if !b.FileExists(alias) {
		t.Fatal("alias missing")
	}
	v.AddFile("/TV/release/test.rar", VFSFile{Checksum: 123, Size: 10})
	if len(b.ListDir("/Incomplete Releases")) != 0 || b.FileExists(alias) {
		t.Fatal("complete release still linked")
	}
	v.DeleteFile("/TV/release/test.rar")
	if len(b.ListDir("/Incomplete Releases")) != 1 {
		t.Fatal("lost incomplete status")
	}
	v.RenameFile("/TV/release", "/ARCHiVE/TV/release")
	entries = b.ListDir("/Incomplete Releases")
	if len(entries) != 1 || entries[0].LinkTarget != "/ARCHiVE/TV/release" {
		t.Fatalf("archive: %+v", entries)
	}
	if strings.Contains(entries[0].Name, "/") {
		t.Fatal("invalid alias name")
	}
	if b.FileExists(alias) {
		t.Fatal("old alias survives move")
	}
	v.DeleteFile("/ARCHiVE/TV/release")
	if len(b.ListDir("/Incomplete Releases")) != 0 {
		t.Fatal("deleted release shown")
	}
}

func TestReleaseCollectionsNukedAndRestart(t *testing.T) {
	b := collectionTestBridge()
	v := b.sm.GetVFS()
	v.AddFile("/TV/[NUKED]-release", VFSFile{IsDir: true})
	if len(b.ListDir("/Nuked Releases")) != 1 {
		t.Fatal("nuke missing")
	}
	v.RenameFile("/TV/[NUKED]-release", "/ARCHiVE/TV/[NUKED]-release")
	if b.ListDir("/Nuked Releases")[0].LinkTarget != "/ARCHiVE/TV/[NUKED]-release" {
		t.Fatal("nuke archive move")
	}
	v.RenameFile("/ARCHiVE/TV/[NUKED]-release", "/ARCHiVE/TV/release")
	if len(b.ListDir("/Nuked Releases")) != 0 {
		t.Fatal("unnuked shown")
	}
	addCollectionRelease(v, "/TV/deleted")
	v.DeleteFile("/TV/deleted")
	state := filepath.Join(t.TempDir(), "vfs.gob")
	if err := v.SaveToDisk(state); err != nil {
		t.Fatal(err)
	}
	other := collectionTestBridge()
	if err := other.sm.GetVFS().LoadFromDisk(state); err != nil {
		t.Fatal(err)
	}
	if len(other.ListDir("/Incomplete Releases")) != 0 {
		t.Fatal("deleted release reappeared after restart")
	}
	if v.GetFile("/Incomplete Releases") != nil {
		t.Fatal("collection persisted in VFS")
	}
}

func TestReleaseCollectionsNamesAndReadOnly(t *testing.T) {
	b := collectionTestBridge()
	for _, p := range []string{"/TV/release", "/FOREIGN/TV/release"} {
		addCollectionRelease(b.sm.GetVFS(), p)
	}
	entries := b.ListDir("/Incomplete Releases")
	if len(entries) != 2 || entries[0].Name == entries[1].Name {
		t.Fatal(entries)
	}
	if err := b.MakeDir("/Incomplete Releases/test", "u", "g"); err == nil {
		t.Fatal("allowed mkdir")
	}
	if err := b.DeleteFile("/Nuked Releases"); err == nil {
		t.Fatal("allowed delete")
	}
	if err := b.RenameFile("/TV/release", "/", "Incomplete Releases"); err == nil {
		t.Fatal("allowed replacement")
	}
	b.SetReleaseCollections(core.ReleaseCollectionsConfig{})
	if b.FileExists("/Incomplete Releases") {
		t.Fatal("disabled collection visible")
	}
	b.SetReleaseCollections(core.ReleaseCollectionsConfig{Incomplete: core.ReleaseCollectionConfig{Enabled: true, Name: "Missing"}})
	if !b.FileExists("/Missing") || b.FileExists("/Incomplete Releases") {
		t.Fatal("name rehash")
	}
	b.sm.GetVFS().AddFile("/Missing", VFSFile{IsDir: true})
	if b.IsReleaseCollectionPath("/Missing") {
		t.Fatal("shadowed real directory")
	}
}

func TestReleaseCollectionsConcurrentChanges(t *testing.T) {
	b := collectionTestBridge()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			addCollectionRelease(b.sm.GetVFS(), "/TV/release")
			b.sm.GetVFS().DeleteFile("/TV/release")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			b.ListDir("/Incomplete Releases")
			b.ListDir("/Nuked Releases")
		}
	}()
	wg.Wait()
}

func TestFixReleasesIgnoreStaleMarkersAndPartialCounts(t *testing.T) {
	b := collectionTestBridge()
	v := b.sm.GetVFS()
	b.sm.SetStatusMarkerConfig(zipscript.Config{Enabled: true, Incomplete: zipscript.IncompleteConfig{Enabled: true, NoSFVIndicator: "[no-sfv]-%0"}})
	v.AddFile("/TV/Show.NFOFIX-GRP", VFSFile{IsDir: true})
	v.AddSymlink("/TV/[no-sfv]-Show.NFOFIX-GRP", "/TV/Show.NFOFIX-GRP")
	addCollectionRelease(v, "/TV/Show.SAMPLEFIX-GRP")
	addCollectionRelease(v, "/TV/Show.DIRFIX-GRP")
	if got := b.ListDir("/Incomplete Releases"); len(got) != 0 {
		t.Fatalf("fix in incomplete collection: %v", got)
	}
}

func TestReleaseCollectionDates(t *testing.T) {
	b := collectionTestBridge()
	v := b.sm.GetVFS()
	check := func(incomplete, nuked int64) {
		t.Helper()
		list := b.ListDir("/")
		for root, want := range map[string]int64{"/Incomplete Releases": incomplete, "/Nuked Releases": nuked} {
			e, ok := b.GetPathEntry(root)
			if !ok || e.ModTime != want || want <= 0 {
				t.Fatalf("%s: got %d, want %d", root, e.ModTime, want)
			}
			target, ok := b.GetPathEntry(e.LinkTarget)
			if !ok || target.ModTime != want {
				t.Fatalf("target %s: got %d, want %d", e.LinkTarget, target.ModTime, want)
			}
			found := false
			for _, entry := range list {
				if entry.Name == e.Name {
					found = entry.ModTime == want && entry.IsSymlink
				}
			}
			if !found {
				t.Fatalf("root listing missing dated link %s", root)
			}
		}
	}
	check(collectionStartup, collectionStartup)
	const old = 1600000000
	for i, name := range []string{"Game_AMIGA-FIX_LTD", "Show-GRP", "Show.NFOFIX-GRP"} {
		p := "/TV/" + name
		ts := int64(old + i)
		v.AddFile(p, VFSFile{IsDir: true, LastModified: ts})
		v.AddFile(p+"/test.sfv", VFSFile{Size: 10, Checksum: 42, LastModified: ts})
		v.SetSFVDataWithChecksum(p, "test.sfv", 42, map[string]uint32{"test.rar": 123})
	}
	v.AddFile("/TV/[NUKED]-Older", VFSFile{IsDir: true, LastModified: old + 3})
	v.AddFile("/TV/[NUKED]-Newest", VFSFile{IsDir: true, LastModified: old + 4})
	check(old+1, old+4)
	v.DeleteFile("/TV/[NUKED]-Newest")
	v.AddFile("/TV/Show-GRP/test.rar", VFSFile{Checksum: 123, Size: 10})
	check(old, old+3)
	v.DeleteFile("/TV/Game_AMIGA-FIX_LTD")
	v.DeleteFile("/TV/[NUKED]-Older")
	check(collectionStartup, collectionStartup)
}

func TestReleaseCollectionsMarkersAndZIP(t *testing.T) {
	b := collectionTestBridge()
	v := b.sm.GetVFS()
	b.sm.SetStatusMarkerConfig(zipscript.Config{Enabled: true, Incomplete: zipscript.IncompleteConfig{Enabled: true, Indicator: "[incomplete]-%0", NoSFVIndicator: "[no-sfv]-%0"}})
	v.AddFile("/TV/empty", VFSFile{IsDir: true})
	v.AddSymlink("/TV/[no-sfv]-empty", "/TV/empty")
	if len(b.ListDir("/Incomplete Releases")) != 1 {
		t.Fatal("no-SFV marker missing")
	}
	v.DeleteFile("/TV/empty")
	if len(b.ListDir("/Incomplete Releases")) != 0 {
		t.Fatal("dangling marker shown")
	}
	addCollectionRelease(v, "/TV/complete")
	v.AddFile("/TV/complete/test.rar", VFSFile{Size: 10, Checksum: 123})
	v.AddSymlink("/TV/[incomplete]-complete", "/TV/complete")
	if len(b.ListDir("/Incomplete Releases")) != 0 {
		t.Fatal("stale incomplete marker shown")
	}
	v.AddFile("/0DAY/zip", VFSFile{IsDir: true})
	v.AddFile("/0DAY/zip/file_id.diz", VFSFile{Checksum: 321})
	v.CacheZipExpectedParts("/0DAY/zip", 2, 321)
	v.AddFile("/0DAY/zip/a.zip", VFSFile{Size: 10})
	if len(b.ListDir("/Incomplete Releases")) != 1 {
		t.Fatal("missing ZIP part not shown")
	}
	v.AddFile("/0DAY/zip/b.zip", VFSFile{Size: 10})
	if len(b.ListDir("/Incomplete Releases")) != 0 {
		t.Fatal("complete ZIP shown")
	}
}

func TestReleaseCollectionsIgnoreLegacyAliasChildren(t *testing.T) {
	b := collectionTestBridge()
	v := b.sm.GetVFS()
	addCollectionRelease(v, "/!Today_FLAC/release")
	v.AddSymlink("/!Today_FLAC", "/FLAC/1125")
	if len(b.ListDir("/Incomplete Releases")) != 0 {
		t.Fatal("legacy alias subtree exposed a dangling target")
	}
	addCollectionRelease(v, "/FLAC/1125/release")
	entries := b.ListDir("/Incomplete Releases")
	if len(entries) != 1 || entries[0].LinkTarget != "/FLAC/1125/release" {
		t.Fatalf("canonical target: %+v", entries)
	}
}
