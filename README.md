<p align="center">
  <img src="docs/assets/weaveftpd-banner.png" alt="WeaveFTPd banner">
</p>

# WeaveFTPd

WeaveFTPd is a distributed FTP server written in Go. The master handles logins,
permissions and a shared virtual filesystem. Storage slaves transfer files,
either directly to clients or through the master.

It supports FTP over TLS, FXP, CRC/SFV and ZIP verification, race statistics,
plugins and an optional IRC sitebot.

[Documentation](https://github.com/WeaveFTPd/WeaveFTPd/wiki) | [Changelog](CHANGELOG) | [Updates](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Update-and-Maintenance)

## Quick start

Choose one installation method. A working site needs a master and at least
one storage slave. Both can run on the same host.

### Docker

On Linux x86_64 with Docker Engine and Compose v2:

```bash
git clone https://github.com/WeaveFTPd/WeaveFTPd.git
cd WeaveFTPd
bash docker/setup.sh
```

The installer configures and starts both containers. See the
[Docker quickstart](docker/QUICKSTART.md) for first login, ports and updates.

### Native Linux

From the repository root, run the guided installer:

```bash
./setup.sh install
```

**Change the example account password before exposing the server.**
Review `etc/config.yml` before starting the daemon. Follow
[Installation and Setup](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Installation-and-Setup)
to configure the slave and optional sitebot. Use a separate client certificate
for each slave. See [Master-Slave Authentication](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Master-Slave-Authentication)
for certificate setup and IP restrictions.

## Documentation

| Task | Guide |
| --- | --- |
| Configure the server | [Configuration](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Configuration) · [Master example](etc/config-example.yml) · [Slave example](etc/config-slave-example.yml) |
| Manage users and permissions | [Access and credits](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Access-and-Credits) · [SITE commands](https://github.com/WeaveFTPd/WeaveFTPd/wiki/SITE-Commands) |
| Manage storage | [Storage and remerge](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Storage-and-Remerge) · [VFS sync API](https://github.com/WeaveFTPd/WeaveFTPd/wiki/VFS-Sync-API) |
| Configure plugins | [Daemon plugins](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Daemon-Plugins) · [Spacekeeper](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Spacekeeper-Plugin) |
| Set up IRC | [Sitebot](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Sitebot) · [Sitebot plugins](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Sitebot-Plugins) |

## License and credits

MIT. Inspired by [drftpd](https://github.com/drftpd-ng/drftpd), [glftpd](https://glftpd.io), and [pzs-ng](https://github.com/pzs-ng/pzs-ng).
