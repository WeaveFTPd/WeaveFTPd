package core

import (
	"testing"
	"weaveftpd/internal/acl"
	"weaveftpd/internal/user"
)

func TestReleaseCollectionsConfig(t *testing.T) {
	if err := (ReleaseCollectionsConfig{}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"..", "/bad", "a/b", "a\\b", "bad\nname", "[Nuked Releases]"} {
		cfg := ReleaseCollectionsConfig{Incomplete: ReleaseCollectionConfig{Name: name}}
		if cfg.Validate() == nil {
			t.Fatalf("accepted %q", name)
		}
	}
}

func TestReleaseCollectionsSymlinkFormatting(t *testing.T) {
	e := MasterFileEntry{Name: "[Incomplete Releases]", IsDir: true, IsSymlink: true, LinkTarget: "/.weaveftpd-incomplete-releases"}
	if ftpListMode(e) != "lrwxrwxrwx" {
		t.Fatal("collection root must be listed as a symlink")
	}
	if mlsdSymlinkType(e) != "OS.unix=slink:/.weaveftpd-incomplete-releases" {
		t.Fatal("MLSD must advertise the symlink target")
	}
}

func TestReleaseCollectionsACL(t *testing.T) {
	s := &Session{Config: &Config{ACLBasePath: "/"}, User: &user.User{Name: "test"}, ACLEngine: &acl.Engine{RulesByType: map[string][]acl.Rule{
		"list": {{Type: "list", Path: "/PUBLIC/*", Requirement: &acl.Requirement{Anyone: true}}},
	}}}
	entries := []MasterFileEntry{{Name: "public", CollectionLink: true, LinkTarget: "/PUBLIC/release"}, {Name: "private", CollectionLink: true, LinkTarget: "/PRIVATE/release"}}
	got := s.filterReleaseCollectionEntries(entries)
	if len(got) != 1 || got[0].Name != "public" {
		t.Fatalf("ACL leak: %+v", got)
	}
}
