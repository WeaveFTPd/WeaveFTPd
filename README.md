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

### Windows Console Setup

Native Windows does not need OpenSSL or a service wrapper. From PowerShell,
allow scripts for the current window and run the console installer:

```powershell
Set-ExecutionPolicy -Scope Process Bypass
.\setup.ps1 -Mode install -Config both
```

The script downloads Go 1.25 when Go is missing or too old, builds the daemon
and sitebot, copies missing config and plugin templates, generates a localhost
TLS/mTLS certificate set, and configures the master and local slave to use it.
The generated client certificate identity matches `slave.name` (default
`LOCAL`). To choose another local slave name on first setup, use:

```powershell
.\setup.ps1 -Mode install -Config both -SlaveName WINDOWS1
```

Start each component in its own PowerShell window:

```powershell
.\run-master.ps1
.\run-slave.ps1
.\run-sitebot.ps1
```

Windows uses a regular append-only event file instead of a Unix FIFO; the
installer gives the daemon and sitebot the same path automatically. The
generated server certificate covers only `localhost`, `127.0.0.1`, and `::1`.
When the Windows slave is behind NAT, set `slave.bind_ip` to the public IP
advertised to FTP clients and `slave.local_bind_ip` to the machine's LAN IP.
Forward the configured FTP control and slave passive-port ranges to that LAN
IP on the router.
For master and slaves on separate machines, issue certificates for the real
hostnames and distribute the master CA and per-slave client identities as
described in [Master-Slave Authentication](docs/Master-Slave-TLS.md).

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

For Docker, follow the [Docker installation guide](https://github.com/WeaveFTPd/WeaveFTPd/wiki/Docker) on the `main` branch.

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
