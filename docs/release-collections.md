# Virtual Release Collections

Master mode can expose two optional read-only virtual symlinks in the FTP root:

```yaml
release_collections:
  incomplete:
    enabled: true
    name: "[Incomplete Releases]"
  nuked:
    enabled: true
    name: "[Nuked Releases]"
```

Both are disabled by default. Names must be distinct single directory names.
Apply changes with `SITE REHASH`. A real root entry takes precedence if its
name collides with a configured collection.

Entries are virtual links to existing VFS directories, not copies or physical
directories. Names include the original parent path, for example
`[ARCHIVE > MP3 > 1124] Release`, without a hash or redundant nuke prefix.
Normal target LIST permissions apply. The root symlinks point to internal virtual
directories (`/.weaveftpd-incomplete-releases` and `/.weaveftpd-nuked-releases`),
which are not separately advertised in root listings or stored on disk.
CWD and PWD retain the configured public name, including when a client follows
the internal symlink target.
Entering a link navigates to the original directory, where normal permissions apply.

Incomplete status uses SFV/ZIP expected file counts and existing incomplete,
missing SFV/NFO and disc marker links. Directories with no known expected files
and no status marker are not guessed to be incomplete. Nuked directories use
WeaveFTPd's `[NUKED]-` naming convention. Collections are rebuilt on access:
completion, UNNUKE, VFS removal and archive renames update them automatically.
Physical changes made outside WeaveFTPd become visible after the normal VFS
refresh/remerge; the collections do not perform disk scans during FTP listings.

Collection paths cannot be used to create physical directories or upload files.
No collection entries are persisted, so old database history cannot recreate links
to releases missing from the current VFS.
