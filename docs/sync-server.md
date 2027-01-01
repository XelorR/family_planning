# Real-time sync server (`fpsync-server`)

`fpsync-server` relays encrypted edits between the devices of one or more families. It
cannot read them: every device encrypts with the family key (AES-256-GCM) before sending,
and the key never leaves the devices. The server keeps an append-only log per family and
streams it to devices over Server-Sent Events.

- [Install as a systemd service (recommended)](#install-as-a-systemd-service)
- [Connect devices](#connect-devices)
- [Reaching the server from outside your home network](#reaching-the-server-from-outside)
- [Manage, upgrade, remove](#manage-upgrade-remove)
- [Run by hand / other systems](#run-by-hand)
- [Behind a reverse proxy with a real certificate](#behind-a-reverse-proxy)
- [Backups](#backups)
- [Troubleshooting](#troubleshooting)

## Install as a systemd service

On any Linux machine with systemd (CachyOS, Arch, Ubuntu, Debian, Fedora, openSUSE, a
Raspberry Pi with a 64-bit OS, a small VPS):

```
git clone https://github.com/xelorr/family_planning && cd family_planning
./build.sh --install-server
```

What it does:

1. Installs the pinned Go into `.tools/` (as for any build), runs the core tests and
   builds `dist/fpsync-server-<version>-linux-<arch>` (x86-64 or arm64). Add `--no-tests`
   to skip the tests.
2. Asks for administrator rights **once** (sudo) and then:
   - creates the system user `fpsync` and the data folder `/var/lib/fpsync-server` (mode 0700);
   - installs the binary as `/usr/local/bin/fpsync-server`;
   - writes the options to `/etc/fpsync-server.env` and the unit to
     `/etc/systemd/system/fpsync-server.service` (sandboxed: own user, read-only system,
     no home access, only the data folder is writable; may bind ports below 1024);
   - enables the service (starts on boot) and starts it.
3. Prints the **server code** and the connection steps.

Options:

| Option | Default | Meaning |
|---|---|---|
| `--server-url URL` | `https://<LAN IP>:8443` | The address devices use. Must start with `https://`. |
| `--server-listen ADDR` | `:8443` | Listen address, e.g. `:443` or `127.0.0.1:8443`. |
| `--server-host NAME` | the LAN IP | Extra names/IPs in the self-signed certificate (repeatable). Devices pin the key, so this is cosmetic. |
| `--server-max-families N` | 20 | How many families may be created on this server. |
| `--server-plain-http` | off | No TLS, for use behind a TLS reverse proxy on the same machine (see below). |
| `--no-tests` | | Skip the core tests. |

`./build.sh --install-server --help` prints the same list.

Running `--install-server` again **upgrades** the binary and rewrites the options while
keeping the data folder — the token and the TLS key stay the same, so every existing code
keeps working.

## Connect devices

The server code looks like `https://192.168.1.10:8443/#v=1&pin=…&token=…` — everything secret
is in the part after `#` (browsers never send it to a server).

1. **First device:** *Settings → Real-time sync*, paste the **server code**, press
   **Create family**. The app creates a random family key and shows the **family code**
   (the server code plus `&key=…`). Press **Copy code**.
2. **Every other device:** paste the **family code**, press **Connect**. Within a few seconds
   the status becomes *online* and the plan appears.

Send the family code only to family members (a messenger is fine; line breaks inserted by
messengers are removed automatically). Anyone with it can read and change the plan. Anyone
with only the server code can create their own family on your server, up to
`--server-max-families`.

Print the server code again at any time:

```
sudo runuser -u fpsync -- /usr/local/bin/fpsync-server -data /var/lib/fpsync-server \
  $(sed -n 's/^FPSYNC_ARGS=//p' /etc/fpsync-server.env) code
```

## Reaching the server from outside

By default the code contains the machine's **LAN address**, which works while the phone is
on the same Wi-Fi. For sync on mobile data choose one of:

- **VPN (simplest and safest):** WireGuard, Tailscale or similar. Reinstall with the VPN
  address: `./build.sh --install-server --server-url https://100.64.0.5:8443`.
- **Port forwarding:** forward TCP 8443 on the router to this machine and use your public
  address or a dynamic-DNS name:
  `./build.sh --install-server --server-url https://myhome.example.net:8443`.
- **A VPS:** install there and use its public name.

After changing the URL the pin and token stay the same, so you can keep the family: replace
the address part (before `/#`) of the family code and *Connect* on every device. Or start
over: *Disconnect*, paste the new server code, *Create family*, share the new family code.

Open the port in the local firewall if one is active (the installer warns you):

```
sudo firewall-cmd --permanent --add-port=8443/tcp && sudo firewall-cmd --reload   # Fedora, openSUSE
sudo ufw allow 8443/tcp                                                           # Ubuntu
```

## Manage, upgrade, remove

```
systemctl status fpsync-server          # state
journalctl -u fpsync-server -f          # logs
sudo nano /etc/fpsync-server.env        # options (FPSYNC_ARGS=...), then:
sudo systemctl restart fpsync-server
git pull && ./build.sh --install-server # upgrade, keeps data and codes
./build.sh --remove-server              # stop + remove binary/unit/options, keep data
./build.sh --remove-server --purge      # also delete /var/lib/fpsync-server and the fpsync user
```

After `--purge` the token and certificate are gone: every device needs a new server code
and a new family (the plans themselves are still on the devices and are uploaded again).

## Run by hand

On macOS, on a system without systemd, or for a quick test:

```
./build.sh --only server                 # → dist/fpsync-server-<version>-linux-<arch>
./dist/fpsync-server-*-linux-x64 -data ./fpsync-data -url https://192.168.1.10:8443
```

Flags (`fpsync-server -h`):

```
-listen :8443            address to listen on
-data fpsync-data        data directory (token, certificate, family logs)
-url https://host:8443   address devices use
-host NAME               host name or IP for the self-signed certificate (repeatable)
-cert FILE -key FILE     use your own TLS certificate instead of the self-signed one
-plain-http              no TLS: only behind a TLS reverse proxy on the same machine
-max-families 20         how many families may be created
-max-family-mb 256       log size limit per family
fpsync-server code       print the connection code and exit
fpsync-server version
```

The server is a single static binary (pure Go, no cgo) for Linux x86-64 and arm64.

## Behind a reverse proxy

With a real certificate (Caddy, nginx + Let's Encrypt) run the server on localhost in
plain HTTP and let the proxy terminate TLS:

```
./build.sh --install-server --server-plain-http \
  --server-listen 127.0.0.1:8080 --server-url https://planner.example.org
```

Caddy example:

```
planner.example.org {
    reverse_proxy 127.0.0.1:8080 {
        flush_interval -1
    }
}
```

For nginx disable buffering for the stream (`proxy_buffering off;`); the server also sends
`X-Accel-Buffering: no`. With `-plain-http` the code contains no pin and devices check the
proxy's certificate the usual way.

## Backups

Back up `/var/lib/fpsync-server` (token, `cert.pem`, `key.pem`, family logs). Losing the
logs is harmless — devices upload their state again. Losing `key.pem` changes the pin and
requires new codes.

## Troubleshooting

| Status on the device | Cause | Fix |
|---|---|---|
| offline, connection refused / timeout | wrong address, server down, firewall | `systemctl status fpsync-server`; open the port; check the URL in the code |
| *The server certificate does not match the fingerprint in the code* | the server's key changed (data folder deleted, `--purge`), or the address points to another server | new server code → *Create family* |
| *The server rejected the access token* | the code is from another server or the token file was replaced | paste the right code |
| *The server rejected the family key* | the family was created with a different key on this server | use the family code from the first device |
| *The server refused to store more data* | `-max-family-mb` or `-max-families` reached | raise the limit in `/etc/fpsync-server.env`, restart |
| online but nothing arrives | different families | make sure every device used the **family** code, not the server code |

Logs: `journalctl -u fpsync-server -n 100`.
